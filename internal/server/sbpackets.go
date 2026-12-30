package server

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"math"
	"sort"
	"strings"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// Handlers for the serverbound play packets beyond the core movement,
// digging, container, and chat set. Each one is routed from
// playServerbound in routes.go; the routing table covers the full 776
// serverbound surface.

// Difficulty values, matching the Change Difficulty packet enum.
const (
	DifficultyPeaceful = 0
	DifficultyEasy     = 1
	DifficultyNormal   = 2
	DifficultyHard     = 3
)

// chatSessionKey is the key material a client offers in Chat Session Update.
type chatSessionKey struct {
	UUID      [16]byte
	ExpiresAt int64
	PublicKey []byte
	Signature []byte
	rsaKey    *rsa.PublicKey
}

// opLevel reports this session's permission level. Vanilla levels:
// 0 player, 1 bypass spawn protection, 2 command blocks/cheats,
// 3 multiplayer management, 4 server administration. The default
// server is open (every player is level 4) so library embeddings and
// scripted tests keep working; the mc-go binary sets OpsRequired and
// loads ops.json for vanilla's behavior.
func (sess *Session) opLevel() int {
	return sess.server.permissionLevel(sess.getName())
}

// SetOpLevel records a permission level for a name the way an
// ops.json entry does — used by the binary's ops.json load and by
// tests seeding the table.
func (s *Server) SetOpLevel(name string, level int) {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	s.ops[name] = level
}

// permissionLevel resolves a player name to a permission level.
func (s *Server) permissionLevel(name string) int {
	if frame := s.commandFrame(name); frame != nil {
		return frame.level
	}
	if !s.OpsRequired {
		return 4
	}
	s.rulesMu.RLock()
	defer s.rulesMu.RUnlock()
	if lvl, ok := s.ops[name]; ok {
		return lvl
	}
	return 0
}

// mode returns the player's current game mode.
func (sess *Session) mode() byte {
	sess.modeMu.RLock()
	defer sess.modeMu.RUnlock()
	return sess.gameMode
}

func (sess *Session) setMode(m byte) {
	sess.modeMu.Lock()
	if sess.gameMode != m {
		sess.prevGameMode = int32(sess.gameMode)
	}
	sess.gameMode = m
	sess.modeMu.Unlock()
	sess.playerRecord.markStateDirty()
}

// Protocol 776 makes the same request as /gamemode on the sender.
func (s *Server) setGameMode(sess *Session, mode byte) {
	if mode > GameModeSpectator {
		return
	}
	if sess.ver.Protocol == ProtocolVersion {
		name := gameModeNames[mode]
		s.sendCommandReply(sess, "gamemode "+name, s.runGamemode(sess.getName(), []string{name}))
		return
	}
	sess.setMode(mode)
	sess.flying = mode == GameModeSpectator
	_ = s.sendAbilities(sess)
	s.broadcastGameEvent(3, float32(mode))
	if mode != GameModeSpectator {
		s.resetSpectatorCameraOwned(sess)
	}
}

// broadcastGameEvent sends a Game Event packet to every session.
func (s *Server) broadcastGameEvent(event byte, value float32) {
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok || sess.state.Load() != StatePlay {
			return true
		}
		_ = s.sendGameEvent(sess, event, value)
		return true
	})
}

// handleChangeDifficulty applies the Change Difficulty packet (op
// level 2, like vanilla) and re-broadcasts the new value.
func (s *Server) handleChangeDifficulty(sess *Session, p protocol.Packet) {
	var d byte
	if sess.ver.Protocol == ProtocolVersion {
		value, ok := s.readPlayVarIntBody(sess, p, "ServerboundChangeDifficultyPacket", 0)
		if !ok {
			return
		}
		// The four difficulty IDs wrap, including for negative VarInts.
		d = byte(value & DifficultyHard)
	} else {
		var err error
		d, err = protocol.NewPacketReader(p.Data).Byte()
		if err != nil || d > DifficultyHard {
			return
		}
	}
	if sess.opLevel() < 2 {
		return
	}
	s.rulesMu.RLock()
	locked := s.difficultyLocked
	s.rulesMu.RUnlock()
	if locked {
		return
	}
	s.setDifficulty(d)
}

// setDifficulty stores the difficulty and fans the Change Difficulty
// packet out to every player.
func (s *Server) setDifficulty(d byte) {
	s.rulesMu.Lock()
	if s.hardcore {
		d = DifficultyHard
	}
	s.difficulty = d
	locked := s.difficultyLocked
	s.rulesMu.Unlock()
	s.broadcastDifficulty(d, locked)
}

func (s *Server) broadcastDifficulty(d byte, locked bool) {
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok || sess.state.Load() != StatePlay {
			return true
		}
		_ = s.sendDifficultyLocked(sess, d, locked)
		return true
	})
}

// sendDifficultyLocked sends Change Difficulty with the lock flag.
func (s *Server) sendDifficultyLocked(sess *Session, d byte, locked bool) error {
	var b protocol.Buffer
	b.Byte(d)
	b.Bool(locked)
	return sess.write(sess.ids().PlayDifficulty, b.Bytes())
}

// handleLockDifficulty flips the /difficulty lock flag (op level 2).
func (s *Server) handleLockDifficulty(sess *Session, p protocol.Packet) {
	if !s.checkFixedPlayBody(sess, p, "ServerboundLockDifficultyPacket", 1) {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	locked, err := readPlayBool(r, sess.ver.Protocol)
	if err != nil {
		return
	}
	if sess.opLevel() < 2 {
		return
	}
	s.rulesMu.Lock()
	s.difficultyLocked = locked
	d := s.difficulty
	s.rulesMu.Unlock()
	if sess.ver.Protocol == ProtocolVersion {
		s.broadcastDifficulty(d, locked)
		return
	}
	s.broadcastDifficulty(d, locked)
}

// handleChangeGameMode applies the Change Game Mode packet (op level 2).
func (s *Server) handleChangeGameMode(sess *Session, p protocol.Packet) {
	mode, ok := s.readPlayVarIntBody(sess, p, "ServerboundChangeGameModePacket", 0)
	if !ok {
		return
	}
	if mode < 0 || mode > GameModeSpectator {
		if sess.ver.Protocol != ProtocolVersion {
			return
		}
		mode = GameModeSurvival
	}
	if sess.opLevel() < 2 {
		return
	}
	s.setGameMode(sess, byte(mode))
}

// handleLegacySetGameRule applies the legacy single-entry request.
func (s *Server) handleLegacySetGameRule(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	name, err := r.String()
	if err != nil {
		return
	}
	value, err := r.String()
	if err != nil {
		return
	}
	if sess.opLevel() < 2 {
		return
	}
	s.rulesMu.Lock()
	if _, ok := s.gameRules[name]; !ok {
		s.rulesMu.Unlock()
		return
	}
	s.gameRules[name] = value
	rules := make(map[string]string, len(s.gameRules))
	for k, v := range s.gameRules {
		rules[k] = v
	}
	s.rulesMu.Unlock()
	if name == "minecraft:advance_time" {
		s.worldClockRuleChanged()
	}
	s.broadcastGameRules(rules)
}

// gameRuleValues encodes the Game Rule Values body: a prefixed array of
// name/value string pairs.
func gameRuleValues(rules map[string]string) []byte {
	names := make([]string, 0, len(rules))
	for name := range rules {
		names = append(names, name)
	}
	sort.Strings(names)
	var b protocol.Buffer
	b.VarInt(int32(len(names)))
	for _, name := range names {
		b.String(name)
		b.String(rules[name])
	}
	return b.Bytes()
}

// broadcastGameRules sends the game-rule table to every player.
func (s *Server) broadcastGameRules(rules map[string]string) {
	body := gameRuleValues(rules)
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok || sess.state.Load() != StatePlay {
			return true
		}
		_ = sess.write(sess.ids().PlayGameRuleValuesCB, body)
		return true
	})
}

// sendGameRules answers a "request game rule values" client status.
func (s *Server) sendGameRules(sess *Session) error {
	s.rulesMu.RLock()
	rules := make(map[string]string, len(s.gameRules))
	for k, v := range s.gameRules {
		rules[k] = v
	}
	s.rulesMu.RUnlock()
	return sess.write(sess.ids().PlayGameRuleValuesCB, gameRuleValues(rules))
}

// handleBlockEntityTagQuery answers the F3+I block query with a Tag
// Query Response carrying metadata-free saved NBT, or TAG_End when the
// block has no block entity (vanilla's "no NBT" encoding).
func (s *Server) handleBlockEntityTagQuery(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	tx, err := r.VarInt()
	var x, y, z int32
	if err == nil {
		x, y, z, err = r.Position()
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundBlockEntityTagQueryPacket", err, r.Remaining()) || sess.opLevel() < 2 {
		return
	}
	pos := world.Pos{X: int(x), Y: int(y), Z: int(z)}
	tag, err := s.blockQueryTag(sess.dimension(), pos)
	if err != nil {
		// A failed Tag Query encoding is skipped. Only a missing block
		// entity returns a TAG_End to the requester.
		return
	}
	_ = sess.write(sess.ids().PlayTagQueryCB, tagQueryBody(tx, tag))
}

// handleEntityTagQuery answers an operator's F3+I query with saveWithoutId.
// An absent entity has no response, unlike the block-entity query's TAG_End.
func (s *Server) handleEntityTagQuery(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	tx, err := r.VarInt()
	var id int32
	if err == nil {
		id, err = r.VarInt()
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundEntityTagQueryPacket", err, r.Remaining()) || sess.opLevel() < 2 {
		return
	}
	tag, ok := s.entityQueryTag(sess, id)
	if !ok {
		return
	}
	_ = sess.write(sess.ids().PlayTagQueryCB, tagQueryBody(tx, tag))
}

// tagQueryBody frames a Tag Query Response: transaction id, then the
// NBT payload or a bare TAG_End when there is none.
func tagQueryBody(tx int32, tag []byte) []byte {
	var b protocol.Buffer
	b.VarInt(tx)
	if len(tag) == 0 {
		b.Byte(nbt.TagEnd)
	} else {
		b.Write(tag)
	}
	return b.Bytes()
}

// handlePingRequest echoes the play-stage ping as a Pong Response with
// the same id, which is what the client's latency graph measures. The
// body is a Long in both directions; TestPlayPingParity pins that
// against the real server, which disconnects a client that sends the
// 4-byte Int form.
func (s *Server) handlePingRequest(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	id, err := r.Long()
	if extra := r.Remaining(); err != nil || extra != 0 {
		if sess.ver.Protocol == ProtocolVersion {
			s.disconnectPlayDecodeError(sess, p.ID, "ServerboundPingRequestPacket", extra)
		} else {
			s.disconnectWithComponent(sess, translatable("disconnect.genericReason", "Invalid Ping Request"))
		}
		return
	}
	var b protocol.Buffer
	b.Long(id)
	_ = sess.write(sess.ids().PlayPongResponseCB, b.Bytes())
}

const javaPongBodyBytes = 4

// handlePong validates the four-byte reply to a server Ping.
func (s *Server) handlePong(sess *Session, p protocol.Packet) {
	if sess.ver.Protocol == ProtocolVersion && len(p.Data) != javaPongBodyBytes {
		s.disconnectPlayDecodeError(sess, p.ID, "ServerboundPongPacket", len(p.Data)-javaPongBodyBytes)
	}
}

// handleChatAck advances the receiver's standalone acknowledgement offset.
func (s *Server) handleChatAck(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	offset, err := r.VarInt()
	if sess.ver.Protocol != ProtocolVersion {
		if err == nil {
			sess.lastChatAck.Store(offset)
		}
		return
	}
	const packetType = "ServerboundChatAckPacket"
	if err != nil {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
		return
	}
	if extra := r.Remaining(); extra != 0 {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, extra)
		return
	}
	if !sess.chatDelivery.advance(offset) {
		s.disconnectWithComponent(sess, translatable(chatValidationFailed))
	}
}

// The Play reader prepares 776 session updates before entering the simulation.
// This handler retains the legacy profile's session update behavior.
func (s *Server) handleChatSessionUpdate(sess *Session, p protocol.Packet) {
	if sess.ver.Protocol == ProtocolVersion {
		return
	}
	if key, ok := decodeChatSession(p.Data, false); ok {
		sess.chatSession = &key
	}
}

func decodeChatSession(data []byte, latest bool) (chatSessionKey, bool) {
	r := protocol.NewPacketReader(data)
	id, err := r.UUID()
	if err != nil {
		return chatSessionKey{}, false
	}
	expires, err := r.Long()
	if err != nil {
		return chatSessionKey{}, false
	}
	keyLimit, signatureLimit := int32(r.Remaining()), int32(r.Remaining())
	var rsaKey *rsa.PublicKey
	if latest {
		keyLimit, signatureLimit = 512, 4096
	}
	pub, ok := readChatSessionBytes(r, keyLimit)
	if !ok {
		return chatSessionKey{}, false
	}
	sig, ok := readChatSessionBytes(r, signatureLimit)
	if !ok {
		return chatSessionKey{}, false
	}
	if latest {
		parsed, err := x509.ParsePKIXPublicKey(pub)
		key, ok := parsed.(*rsa.PublicKey)
		if err != nil || !ok || r.Remaining() != 0 {
			return chatSessionKey{}, false
		}
		pub, err = x509.MarshalPKIXPublicKey(key)
		if err != nil {
			return chatSessionKey{}, false
		}
		rsaKey = key
	}
	return chatSessionKey{
		UUID: id, ExpiresAt: expires, PublicKey: pub, Signature: sig, rsaKey: rsaKey,
	}, true
}

func readChatSessionBytes(r *protocol.PacketReader, limit int32) ([]byte, bool) {
	size, err := r.VarInt()
	if err != nil || size < 0 || size > limit || int(size) > r.Remaining() {
		return nil, false
	}
	value, err := r.Read(int(size))
	return value, err == nil
}

func (s *Server) handleCustomPayload(sess *Session, p protocol.Packet) {
	if accepted, extra := sess.applyCustomPayload(p.Data); !accepted && sess.ver.Protocol == ProtocolVersion {
		s.disconnectPlayDecodeError(sess, IDPlayCustomPayloadSB, "ServerboundCustomPayloadPacket", extra)
	}
}

func (sess *Session) applyCustomPayload(data []byte) (accepted bool, extra int) {
	r := protocol.NewPacketReader(data)
	latest := sess.ver.Protocol == ProtocolVersion
	readString := r.String
	if latest {
		readString = func() (string, error) { return readJavaString(r, protocol.MaxStringLen) }
	}
	channel, err := readString()
	if err != nil {
		return false, 0
	}
	if latest {
		if !validJavaIdentifier(channel) {
			return false, 0
		}
		if channel != "minecraft:brand" && channel != "brand" && channel != ":brand" {
			return r.Remaining() <= 32767, 0
		}
	} else if channel != "minecraft:brand" && channel != "MC|Brand" {
		return true, 0
	}
	brand, err := readString()
	if err != nil {
		return false, 0
	}
	if extra := r.Remaining(); latest && extra != 0 {
		return false, extra
	}
	sess.brandMu.Lock()
	sess.customBrand = brand
	sess.brandMu.Unlock()
	return true, 0
}

// Brand reports the client brand this session announced, "" if none.
func (sess *Session) Brand() string {
	sess.brandMu.Lock()
	defer sess.brandMu.Unlock()
	return sess.customBrand
}

// handleDebugSubscriptionRequest replaces the session's debug
// subscription set — vanilla's ServerPlayer.updateDebugSubscribers.
// Registry ids index vanilla's debug_subscription registry in bootstrap
// order; 0 (dedicated_server_tick_time) is the one mc-go serves, the
// rest are stored for the remaining debug-value streams.
func (s *Server) handleDebugSubscriptionRequest(sess *Session, p protocol.Packet) {
	const packetType = "ServerboundDebugSubscriptionRequestPacket"
	native := sess.ver.Protocol == ProtocolVersion
	var domain *javaBuiltinDomain
	limit := int32(4096)
	if native {
		limit = 32
		domain = builtinDomain(ProtocolVersion, "minecraft:debug_subscription")
	}
	r := protocol.NewPacketReader(p.Data)
	n, err := r.VarInt()
	if err != nil || n < 0 || n > limit {
		if native {
			s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
		}
		return
	}
	subs := make(map[int32]struct{}, n)
	for i := int32(0); i < n; i++ {
		var id int32
		id, err = r.VarInt()
		if err != nil {
			break
		}
		if native && (domain == nil || id < 0 || int(id) >= len(domain.names)) {
			s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
			return
		}
		subs[id] = struct{}{}
	}
	if s.checkDecodedPlayBody(sess, p, packetType, err, r.Remaining()) {
		sess.debugSubs.Store(&subs)
	}
}

// debugSampleTick flushes one debug_sample per wall-clock tick to every
// subscribed session — ServerDebugSubscribers.tick for
// dedicated_server_tick_time ships the tick's measured nanos as the
// RemoteDebugSampleType.TICK_TIME (0) sample. It is a wall tick, not a
// game tick: the stream keeps flowing while the game clock is frozen.
func (s *Server) debugSampleTick(full, work, idle, legacyTick time.Duration) {
	idle = min(idle, full)
	work = min(work, full-idle)
	tasks := full - work - idle
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay || !sess.spawned.Load() {
			return true
		}
		subs := sess.debugSubs.Load()
		if subs == nil {
			return true
		}
		if _, ok := (*subs)[0]; !ok {
			return true
		}
		native := sess.ver.Protocol == ProtocolVersion
		if native && !s.canReceiveDebugSubscription(sess) {
			return true
		}
		var b protocol.Buffer
		if native {
			b.VarInt(4)
			b.Long(full.Nanoseconds())
			b.Long(work.Nanoseconds())
			b.Long(tasks.Nanoseconds())
			b.Long(idle.Nanoseconds())
		} else {
			b.VarInt(1)
			b.Long(legacyTick.Nanoseconds())
		}
		b.VarInt(0) // RemoteDebugSampleType.TICK_TIME
		_ = sess.write(sess.ids().PlayDebugSample, b.Bytes())
		return true
	})
}

// Container button ids, from the menus that have button handlers: the
// lectern turns pages and takes its book back, the stonecutter picks a
// recipe, the loom picks a pattern, and the enchantment table picks an
// offer.
const (
	lecternButtonPrev = 1
	lecternButtonNext = 2
	lecternButtonTake = 3
)

// handleContainerButtonClick routes a decoded button to the active menu.
// Protocol 776 spectators may view the menu but cannot activate its buttons.
func (s *Server) handleContainerButtonClick(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	win, err := r.VarInt()
	var button int32
	if err == nil {
		button, err = r.VarInt()
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundContainerButtonClickPacket", err, r.Remaining()) {
		return
	}
	sess.recordPlayerAction()
	if sess.ver.Protocol == ProtocolVersion && sess.mode() == GameModeSpectator {
		return
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	if w == nil || w.container == nil || w.id != win {
		return
	}
	if sess.ver.Protocol == ProtocolVersion && !blockMenuStillValid(sess, w) {
		return
	}
	if w.container.spec.menu == menuEnchantment {
		s.enchantButton(sess, w, button)
		return
	}
	if w.container.spec.menu == menuStonecutter {
		s.stonecutterSelect(sess, w, button)
		return
	}
	if w.container.spec.menu == menuLoom {
		s.loomSelect(sess, w, button)
		return
	}
	if w.container.spec.menu != menuLectern {
		return
	}
	// LecternMenu.clickMenuButton: 1/2 step the page, 3 takes the
	// book, >= 100 jumps to page-100.
	switch button {
	case lecternButtonTake:
		s.lecternTakeBook(sess, w)
	case lecternButtonPrev, lecternButtonNext:
		delta := int32(-1)
		if button == lecternButtonNext {
			delta = 1
		}
		w.dim.containers.mu.Lock()
		cur := w.container.page
		w.dim.containers.mu.Unlock()
		s.lecternSetPage(w, w.pos, cur+delta)
	default:
		if button >= 100 {
			s.lecternSetPage(w, w.pos, button-100)
		}
	}
}

// handleContainerSlotStateChanged records a crafter slot toggle. The
// crafter is the only menu with per-slot states.
func (s *Server) handleContainerSlotStateChanged(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	slot, err := r.VarInt()
	var win int32
	var enabled bool
	if err == nil {
		win, err = r.VarInt()
	}
	if err == nil {
		enabled, err = readPlayBool(r, sess.ver.Protocol)
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundContainerSlotStateChangedPacket", err, r.Remaining()) {
		return
	}
	currentProtocol := sess.ver.Protocol == ProtocolVersion
	if currentProtocol && sess.mode() == GameModeSpectator {
		return
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	if w == nil || w.container == nil || w.id != win || !w.container.spec.crafter {
		return
	}
	if slot < 0 || slot > 8 {
		return
	}
	c := w.container
	mask := uint16(1 << uint(slot))
	w.dim.containers.mu.Lock()
	if currentProtocol && (!c.slots[slot].Empty() || (c.disabled&mask == 0) == enabled) {
		w.dim.containers.mu.Unlock()
		return
	}
	if enabled {
		c.disabled &^= mask
	} else {
		c.disabled |= mask
	}
	w.dim.containers.mu.Unlock()
	// CrafterMenu.clickMenuButton → setSlotState: the slot-enable lands
	// in the menu's containerData and broadcasts to every viewer —
	// SLOT_DISABLED=1, SLOT_ENABLED=0 on the wire.
	val := int32(0)
	if !enabled {
		val = 1
	}
	s.broadcastContainerProp(c, int16(slot), val)
}

// handleResourcePackResponse applies the configured requirement during Play.
func (s *Server) handleResourcePackResponse(sess *Session, p protocol.Packet) {
	if sess.ver.Protocol != ProtocolVersion {
		return
	}
	action, trailing, valid := readResourcePackAction(p.Data)
	if !valid || trailing != 0 {
		s.disconnectPlayDecodeError(sess, IDPlayResourcePackSB, resourcePackResponsePacket, trailing)
		return
	}
	if pack := s.resourcePack; action == resourcePackDeclined && pack != nil && pack.required {
		s.disconnectWithComponent(sess, translatable(requiredResourcePackDisconnect))
	}
}

// handlePlayerLoaded opens the body's terrain-load interaction gate after
// validating the empty-body packet.
func (s *Server) handlePlayerLoaded(sess *Session, p protocol.Packet) {
	if s.rejectTrailingPlayData(sess, p, "player_loaded", "ServerboundPlayerLoadedPacket") {
		return
	}
	sess.loaded.Store(true)
}

// handleSeenAdvancements records which advancement tab the client
// opened and echoes select_advancements_tab back — vanilla's
// handleSeenAdvancements resolves the tab id to an AdvancementHolder
// and calls PlayerAdvancements.setSelectedTab, which emits the packet
// whenever the stored selection changes. The tab id field is only
// present for the OPENED_TAB action.
func (s *Server) handleSeenAdvancements(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	action, err := r.VarInt()
	native := sess.ver.Protocol == ProtocolVersion
	var tab string
	if err == nil && action == 0 {
		if native {
			tab, err = readJavaString(r, protocol.MaxStringLen)
		} else {
			tab, err = r.String()
		}
	}
	if err == nil && native && (action < 0 || action > 1 || (action == 0 && !validJavaIdentifier(tab))) {
		s.disconnectPlayDecodeError(sess, p.ID, "ServerboundSeenAdvancementsPacket", 0)
		return
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundSeenAdvancementsPacket", err, r.Remaining()) || action != 0 {
		return
	}
	if native && (!strings.ContainsRune(tab, ':') || strings.HasPrefix(tab, ":")) {
		tab = "minecraft:" + strings.TrimPrefix(tab, ":")
	}
	sess.bookMu.Lock()
	if sess.seenAdvTabs == nil {
		sess.seenAdvTabs = map[string]bool{}
	}
	sess.seenAdvTabs[tab] = true
	sess.bookMu.Unlock()
	s.advSetSelectedTab(sess, tab)
}

// A missing identifier is ignored. A known advancement without a
// selectable root clears the current tab, including an unattached
// child. Use the server's definitions even before any progress is
// visible to this player.
func (s *Server) resolveAdvancementTab(id string) (selected string, known bool) {
	def := s.gameAdvTable()[id]
	if def == nil {
		return "", false
	}
	if def.parent == "" && def.hasDisplay {
		return id, true
	}
	return "", true
}

func (s *Server) advSetSelectedTab(sess *Session, tab string) {
	next, known := s.resolveAdvancementTab(tab)
	if !known {
		return
	}
	sess.bookMu.Lock()
	if sess.lastAdvTab == next {
		sess.bookMu.Unlock()
		return
	}
	sess.lastAdvTab = next
	sess.bookMu.Unlock()
	var b protocol.Buffer
	if next == "" {
		b.Bool(false)
	} else {
		b.Bool(true)
		b.String(next)
	}
	_ = sess.write(sess.ids().PlaySelectAdvancementsTab, b.Bytes())
}

// handleRecipeBookChangeSettings stores the recipe-book UI toggles.
// Protocol 776 publishes those values in the Play join burst.
func (s *Server) handleRecipeBookChangeSettings(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	book, err := r.VarInt()
	if err == nil && (book < 0 || book >= int32(len(sess.bookOpen))) {
		if sess.ver.Protocol == ProtocolVersion {
			s.disconnectPlayDecodeError(sess, p.ID, "ServerboundRecipeBookChangeSettingsPacket", 0)
		}
		return
	}
	var open, filter bool
	if err == nil {
		open, err = readPlayBool(r, sess.ver.Protocol)
	}
	if err == nil {
		filter, err = readPlayBool(r, sess.ver.Protocol)
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundRecipeBookChangeSettingsPacket", err, r.Remaining()) {
		return
	}
	sess.bookMu.Lock()
	sess.bookOpen[book] = open
	sess.bookFilter[book] = filter
	sess.bookMu.Unlock()
	if sess.ver.Protocol != ProtocolVersion {
		_ = s.sendRecipeBookSettingsFor(sess)
	}
}

// sendRecipeBookSettingsFor encodes the recipe-book toggles in the
// vanilla order: open/filtering per book type — crafting, furnace,
// blast furnace, smoker — so the packet carries eight booleans.
func (s *Server) sendRecipeBookSettingsFor(sess *Session) error {
	sess.bookMu.Lock()
	body := [8]bool{}
	for i := 0; i < 4; i++ {
		body[i*2], body[i*2+1] = sess.bookOpen[i], sess.bookFilter[i]
	}
	sess.bookMu.Unlock()
	var b protocol.Buffer
	for _, v := range body {
		b.Bool(v)
	}
	return sess.write(sess.ids().PlayRecipeBookSet, b.Bytes())
}

// handleRecipeBookSeenRecipe dismisses the new-recipe highlight for the
// display's parent recipe. The next book snapshot carries the new state.
func (s *Server) handleRecipeBookSeenRecipe(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	id, err := r.VarInt()
	if !s.checkDecodedPlayBody(sess, p, "ServerboundRecipeBookSeenRecipePacket", err, r.Remaining()) {
		return
	}
	profile, err := sess.javaProfile()
	if err != nil {
		return
	}
	index, ok := profile.recipeCanonicalIndex(id)
	if !ok {
		return
	}
	id = int32(index)
	seen := true
	if sess.ver.Protocol != ProtocolVersion {
		if flag, err := r.Bool(); err == nil {
			seen = flag
		}
	}
	sess.recipesMu.Lock()
	defer sess.recipesMu.Unlock()
	if sess.ver.Protocol == ProtocolVersion && !sess.unlockedRecipes[index] {
		return
	}
	if sess.seenRecipes == nil {
		sess.seenRecipes = map[int32]bool{}
	}
	if seen {
		sess.seenRecipes[id] = true
	} else {
		delete(sess.seenRecipes, id)
	}
}

// handleRenameItem applies an anvil rename: the name becomes the open
// menu's pending field and the output recomputes. Vanilla ignores the
// packet when the open menu is not an anvil and drops a name past the
// field's 50-character cap, which is what the checks reproduce.
func (s *Server) handleRenameItem(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	var name string
	var err error
	if sess.ver.Protocol == ProtocolVersion {
		name, err = readJavaString(r, protocol.MaxStringLen)
		if !s.checkDecodedPlayBody(sess, p, "ServerboundRenameItemPacket", err, r.Remaining()) {
			return
		}
	} else {
		name, err = r.String()
		if err != nil {
			return
		}
	}
	name, valid := anvilValidatedName(name)
	if !valid {
		return
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	if !openWindowKindAnvil(w) || sess.ver.Protocol == ProtocolVersion && !blockMenuStillValid(sess, w) {
		return
	}
	sess.windowMu.Lock()
	if sess.window != w {
		sess.windowMu.Unlock()
		return
	}
	w.pendingName = name
	sess.windowMu.Unlock()
	s.anvilSyncResult(sess, w, w.container)
}

// handleSelectTrade is implemented in trade.go (MerchantMenu's
// setSelectionHint + tryMoveItems).

// handleSetBeacon is BeaconMenu.updateEffects: the packet applies only
// while the player has a beacon menu open whose payment slot holds an
// item, the chosen effects must pass validateEffects against the
// pyramid's current level, and a success commits them onto the block
// entity and consumes one payment item.
func (s *Server) handleSetBeacon(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	readEffect := func() (int32, bool, error) {
		if sess.ver.Protocol != ProtocolVersion {
			return r.OptionalVarInt()
		}
		present, err := readPlayBool(r, sess.ver.Protocol)
		if err != nil || !present {
			return 0, present, err
		}
		id, err := r.VarInt()
		if err != nil {
			return 0, false, err
		}
		profile, err := sess.javaProfile()
		if err != nil {
			return 0, false, err
		}
		effect, err := profile.canonicalBuiltinRegistryID("minecraft:mob_effect", id)
		return effect, true, err
	}
	primary, hasPrimary, err := readEffect()
	var secondary int32
	var hasSecondary bool
	if err == nil {
		secondary, hasSecondary, err = readEffect()
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundSetBeaconPacket", err, r.Remaining()) {
		return
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	// Vanilla ignores the packet unless the open menu is a beacon the
	// player is still in range of (AbstractContainerMenu.stillValid).
	if w == nil || w.container == nil || w.container.spec.menu != menuBeacon {
		return
	}
	if !beaconMenuStillValid(sess, w) {
		return
	}
	c := w.container
	w.dim.containers.mu.Lock()
	hasPayment := !c.slots[beaconPayment].Empty()
	w.dim.containers.mu.Unlock()
	var primaryName, secondaryName string
	if hasPrimary {
		if n, ok := MobEffectName(primary); ok {
			primaryName = n
		}
	}
	if hasSecondary {
		if n, ok := MobEffectName(secondary); ok {
			secondaryName = n
		}
	}
	be := w.dim.beacons[w.pos]
	lv := 0
	if be != nil {
		lv = be.levels
	}
	// A paid boost with no primary at level four leaves the menu and
	// its payment untouched. Unpaid choices and other invalid pairs
	// end the connection with the generic disconnect component.
	if hasPayment && lv == 4 && primaryName == "" {
		if tier := beaconRequiredLevels(secondaryName); tier > 0 && tier < 4 {
			return
		}
	}
	if !hasPayment || !validateBeaconEffects(primaryName, secondaryName, lv) {
		s.disconnectPlayOwned(sess, translatable("multiplayer.disconnect.generic"), "Disconnected")
		return
	}
	if be == nil {
		return
	}
	if be.beamVisible {
		s.blockSoundAt(w.dim, w.pos, "block.beacon.power_select", 1, 1)
	}
	be.primary, be.secondary = primaryName, secondaryName
	// paymentSlot.remove(1): one item of the payment stack is consumed.
	w.dim.containers.mu.Lock()
	st := c.slots[beaconPayment]
	if st.Count > 1 {
		st.Count--
		c.slots[beaconPayment] = st
	} else {
		c.slots[beaconPayment] = ItemStack{}
	}
	w.dim.containers.mu.Unlock()
	// Confirmation changes the payment slot without touching the
	// cursor. Every viewer then receives the changed powers in order.
	s.sendContainerMenuSlots(sess, w, []int{beaconPayment})
	s.beaconPropsChanged(w.dim, w.pos)
}

// handleMoveVehicle is vanilla's ServerGamePacketListenerImpl.
// handleMoveVehicle: the driver's reported vehicle position applies
// when it stays within 100 dist² (minus the vehicle's own motion) of
// the last accepted anchor — a bigger jump rubber-bands the driver
// back with a clientbound move_vehicle of the server's position.
// Only the first passenger on a client-controllable vehicle steers
// (boats; saddled steerables).
func (s *Server) handleMoveVehicle(sess *Session, p protocol.Packet) {
	if !s.checkFixedPlayBody(sess, p, "ServerboundMoveVehiclePacket", 3*8+2*4+1) {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	x, err := r.Double()
	if err != nil {
		return
	}
	y, err := r.Double()
	if err != nil {
		return
	}
	z, err := r.Double()
	if err != nil {
		return
	}
	yaw, err := r.Float()
	if err != nil {
		return
	}
	pitch, err := r.Float()
	if err != nil {
		return
	}
	onGround, err := readPlayBool(r, sess.ver.Protocol)
	if err != nil {
		return
	}
	if invalidVehicleNumbers(x, y, z, yaw, pitch) {
		s.disconnectWithComponent(sess, translatable("multiplayer.disconnect.invalid_vehicle_movement"))
		return
	}
	if s.awaitingPlayerTeleport(sess) || sess.ver.Protocol == ProtocolVersion && !sess.clientTerrainReady() {
		return
	}
	vid := sess.riding.Load()
	if vid == 0 {
		return
	}
	ep, ok := s.entities.GetPtr(vid)
	if !ok || ep.Dying {
		return
	}
	// getControllingPassenger == player: the first rider only.
	if len(ep.Passengers) == 0 || ep.Passengers[0] != sess.entityID.Load() {
		return
	}
	name, ok := EntityTypeName(ep.Type)
	if !ok || !vehicleClientDriven(name, ep) {
		return
	}
	// getControllingPassenger's steerable half: Pig/Strider also
	// require the rider's held food-on-a-stick (Player.isHolding
	// covers both hands) — without it the packet drops silently,
	// no correction packet.
	if stick, yes := steerableStick[name]; yes {
		if n, _ := itemNameOf(sess.heldStack().ID); n != stick {
			if n2, _ := itemNameOf(sess.stackAt(slotOffhand).ID); n2 != stick {
				return
			}
		}
	}
	// clampHorizontal (±3.0E7 xz, ±2.0E7 y) and wrapDegrees before the
	// delta check — the packet carries raw doubles/floats.
	x = clampTo(x, -3.0e7, 3.0e7)
	z = clampTo(z, -3.0e7, 3.0e7)
	y = clampTo(y, -2.0e7, 2.0e7)
	yaw = wrapDegrees32(yaw)
	pitch = min(float32(90), max(float32(-90), wrapDegrees32(pitch)))
	dx := x - ep.VehAnchor[0]
	dy := y - ep.VehAnchor[1]
	dz := z - ep.VehAnchor[2]
	motion2 := float64(ep.MotionX*ep.MotionX) + float64(ep.MotionY*ep.MotionY) + float64(ep.MotionZ*ep.MotionZ)
	if float64(dx*dx)+float64(dy*dy)+float64(dz*dz)-motion2 > 100 {
		// "{} (vehicle of {}) moved too quickly!" — reject the move
		// and rubber-band the driver with the server's position.
		s.sendMoveVehicle(sess, ep)
		return
	}
	if sess.ver.Protocol == ProtocolVersion && isBoatEntityName(name) {
		if blocked, ground := s.boatMoveBlocked(sess.dimension(), ep, [3]float64{x, y, z}); blocked {
			// A collision rolls back translation but applies the new look.
			ep.Yaw, ep.Pitch, ep.Grounded = yaw, pitch, ground
			ep.PosDirty, ep.NeedsSync = true, true
			s.sendMoveVehicle(sess, ep)
			return
		}
	}
	sess.setKnownMovement([3]float64{x - ep.X, y - ep.Y, z - ep.Z})
	ep.X, ep.Y, ep.Z = x, y, z
	ep.Yaw, ep.Pitch = yaw, pitch
	ep.Grounded = onGround
	if sess.ver.Protocol != ProtocolVersion {
		ep.VehAnchor = [3]float64{x, y, z}
	}
	ep.PosDirty = true
	ep.NeedsSync = true
	s.mobSyncFlush(ep)
}

// vehicleClientDriven is vanilla's isClientControllableVehicle: boats
// always answer client moves; steerables (pig/strider/happy_ghast) and
// saddleable equines only once saddled.
func vehicleClientDriven(name string, e *Entity) bool {
	if isBoatEntityName(name) {
		return true
	}
	switch name {
	case "pig", "strider", "happy_ghast",
		"horse", "zombie_horse", "skeleton_horse",
		"donkey", "mule", "llama", "trader_llama",
		"camel", "camel_husk":
		return !e.SaddleItem.Empty()
	}
	return false
}

// sendMoveVehicle emits the clientbound move_vehicle packet — the
// driver's rubber-band after a rejected move: x/y/z doubles then
// yaw/pitch floats, mirroring the serverbound shape.
func (s *Server) sendMoveVehicle(sess *Session, e *Entity) {
	var b protocol.Buffer
	b.Double(e.X)
	b.Double(e.Y)
	b.Double(e.Z)
	b.Float(e.Yaw)
	b.Float(e.Pitch)
	_ = sess.write(sess.ids().PlayMoveVehicleCB, b.Bytes())
}

// clampTo is vanilla's clampHorizontal/clampVertical bound.
func clampTo(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// wrapDegrees32 is Mth.wrapDegrees for a float32 angle.
func wrapDegrees32(d float32) float32 {
	// Remainder preserves negative zero and the low degrees of large
	// finite floats even where subtracting whole turns loses precision.
	v := float32(math.Mod(float64(d), 360))
	if v >= 180 {
		return v - 360
	}
	if v < -180 {
		return v + 360
	}
	return v
}

// handlePaddleBoat is vanilla's ServerGamePacketListenerImpl.
// handlePaddleBoat: the controlled vehicle's AbstractBoat gets
// setPaddleState(left, right) — metadata entries 11/12 (bool). Like
// move_vehicle, only the first passenger's input applies, and only
// onto boats. SynchedEntityData.set marks each entry dirty only when
// its value actually changed, so the flush emits just the entries
// whose paddle moved.
func (s *Server) handlePaddleBoat(sess *Session, p protocol.Packet) {
	if !s.checkFixedPlayBody(sess, p, "ServerboundPaddleBoatPacket", 2) {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	left, err := readPlayBool(r, sess.ver.Protocol)
	if err != nil {
		return
	}
	right, err := readPlayBool(r, sess.ver.Protocol)
	if err != nil {
		return
	}
	vid := sess.riding.Load()
	if vid == 0 {
		return
	}
	ep, ok := s.entities.GetPtr(vid)
	if !ok || ep.Dying {
		return
	}
	if len(ep.Passengers) == 0 || ep.Passengers[0] != sess.entityID.Load() {
		return
	}
	name, ok := EntityTypeName(ep.Type)
	if !ok || !isBoatEntityName(name) {
		return
	}
	ep.setBoatPaddles(left, right)
}

// handleBundleItemSelected changes the selected entry in a bundle on the
// current menu. The entry is transient; a subsequent extraction observes it.
func (s *Server) handleBundleItemSelected(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	slot, err := r.VarInt()
	var index int32
	if err == nil {
		index, err = r.VarInt()
	}
	const packetType = "ServerboundSelectBundleItemPacket"
	// The sole negative sentinel is -1. Lower indices fail decoding before
	// checking for trailing bytes or looking up the menu slot.
	if sess.ver.Protocol == ProtocolVersion && index < -1 {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
		return
	}
	remaining := r.Remaining()
	if !s.checkDecodedPlayBody(sess, p, packetType, err, remaining) || remaining != 0 {
		return
	}
	s.selectBundleItem(sess, slot, index)
}

const customClickActionPacket = "ServerboundCustomClickActionPacket"

func (s *Server) handleCustomClickAction(sess *Session, p protocol.Packet) {
	if sess.ver.Protocol != ProtocolVersion {
		return
	}
	if trailing, valid := readCustomClickAction(p.Data); !valid || trailing != 0 {
		s.disconnectPlayDecodeError(sess, IDPlayCustomClickActionSB, customClickActionPacket, trailing)
	}
}

func readCustomClickAction(data []byte) (trailing int, valid bool) {
	r := protocol.NewPacketReader(data)
	id, err := readJavaString(r, protocol.MaxStringLen)
	if err != nil || !validJavaIdentifier(id) {
		return 0, false
	}
	size, err := r.VarInt()
	if err != nil || size <= 0 || size > 65536 || int(size) > r.Remaining() {
		return 0, false
	}
	payload, err := r.Read(int(size))
	if err != nil || nbt.ValidateOptionalUnnamed(bytes.NewReader(payload), 32768, 16) != nil {
		return 0, false
	}
	return r.Remaining(), true
}

// handleEditBook edits or signs the canonical writable-book component.
func (s *Server) handleEditBook(sess *Session, p protocol.Packet) {
	s.handleBookEditPacket(sess, p)
}

// containerSlotBody encodes a Set Container Slot packet: window id,
// state id, slot, then the item stack.
func (sess *Session) containerSlotBody(window int8, slot int16, it ItemStack) []byte {
	var b protocol.Buffer
	b.Byte(byte(window))
	b.VarInt(0) // state id
	b.Short(slot)
	sess.writeSlot(&b, it)
	return b.Bytes()
}

// handlePickItemFromBlock implements middle-click on a block: the item
// form of the target block is selected or placed in a suitable hotbar
// slot. Vanilla
// requires the block to be within reach.
func (s *Server) handlePickItemFromBlock(sess *Session, p protocol.Packet) {
	if !s.checkFixedPlayBody(sess, p, "ServerboundPickItemFromBlockPacket", 9) {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	x, y, z, err := r.Position()
	if err != nil {
		return
	}
	includeData, err := readPlayBool(r, sess.ver.Protocol)
	if err != nil {
		return
	}
	pos := world.Pos{X: int(x), Y: int(y), Z: int(z)}
	if !sess.withinBlockActionRange(pos) {
		return
	}
	blk := sess.world().GetBlock(pos)
	if sess.ver.Protocol != ProtocolVersion {
		if itemID, ok := world.ItemIDForBlockState(blk); ok {
			sess.pickItem(itemID)
		}
		return
	}
	includeData = includeData && sess.mode() == GameModeCreative
	stack := pickedBlockStack(blk, includeData)
	if stack.Empty() {
		return
	}
	g := sess.dimension().genericBE[pos]
	switch {
	case g != nil && g.id == "minecraft:banner":
		pickBannerBlock(g, &stack)
	case g != nil && g.id == potBlockID:
		pickDecoratedPot(g, &stack, includeData)
	case includeData && g != nil && g.id == skullBlockEntityID:
		pickSkull(g, &stack)
	case includeData && g != nil && g.id == hiveBlockID:
		pickHive(g, sess.dimension().bees[pos], &stack)
	case includeData:
		s.addPickedBlockData(sess.dimension(), pos, blk, &stack)
	}
	sess.pickStack(stack)
}

// handlePickItemFromEntity picks an entity's inventory form into the hotbar.
func (s *Server) handlePickItemFromEntity(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	id, err := r.VarInt()
	var includeData bool
	if err == nil {
		includeData, err = readPlayBool(r, sess.ver.Protocol)
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundPickItemFromEntityPacket", err, r.Remaining()) {
		return
	}
	e, ok := s.entities.Get(id)
	if !ok || e.Dim != sess.dimName() || !s.withinInteractRange(sess, &e) {
		return
	}
	if sess.ver.Protocol == ProtocolVersion && !e.FrameItem.Empty() {
		sess.pickStack(e.FrameItem)
		return
	}
	if itemID, ok := pickItemForEntity(e.Type, sess.ver.Protocol); ok {
		sess.pickItem(itemID)
	}
	if sess.ver.Protocol == ProtocolVersion && includeData && sess.mode() == GameModeCreative && sess.opLevel() >= 2 {
		if avatar := s.sessionByEntityID(id); avatar != nil {
			s.sendSystemChatComponent(sess, playerProfileComponent(avatar))
		}
	}
}

// sendSetCursorItem syncs the player's cursor stack (window 0).
func (s *Server) sendSetCursorItem(sess *Session) error {
	it := sess.carriedBuffer()
	var b protocol.Buffer
	sess.writeSlot(&b, it)
	return sess.write(sess.ids().PlaySetCursorItem, b.Bytes())
}

// syncInventory re-sends the whole player inventory window, which is
// what vanilla does after a pick-block swap.
func (sess *Session) syncInventory() {
	_ = sess.server.sendContainerContent(sess)
	_ = sess.server.sendSetCursorItem(sess)
}

// withinReach reports whether pos is inside the player's interaction
// radius (vanilla's 6-unit block reach, measured from the eye height).
func (sess *Session) withinReach(pos world.Pos) bool {
	x, y, z, _, _, _ := sess.Pos()
	dx := x - (float64(pos.X) + 0.5)
	dy := y + 1.62 - (float64(pos.Y) + 0.5)
	dz := z - (float64(pos.Z) + 0.5)
	const reach = 6.0
	return float64(dx*dx)+float64(dy*dy)+float64(dz*dz) <= reach*reach
}

func pickItemForEntity(entityType, protocolVersion int32) (int32, bool) {
	name, ok := EntityTypeName(entityType)
	if !ok {
		return 0, false
	}
	if protocolVersion == ProtocolVersion {
		switch name {
		case "armor_stand", "item_frame", "glow_item_frame", "painting", "end_crystal":
			return world.ItemID(name)
		case "leash_knot":
			return world.ItemID("lead")
		case "spawner_minecart":
			return world.ItemID("minecart")
		}
		if isBoatEntityName(name) || isMinecartName(name) {
			return world.ItemID(name)
		}
	}
	return world.ItemID(name + "_spawn_egg")
}

// handleSpectatorAction decodes this profile's selection at packet0x3e. The
// 775 raw entity ID and776 optional entity ID must not share a numeric decoder.
func (s *Server) handleSpectatorAction(sess *Session, p protocol.Packet) {
	profile, err := sess.javaProfile()
	if err != nil {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	selection, err := profile.decodeSpectatorSelection(r)
	remaining := r.Remaining()
	if !s.checkDecodedPlayBody(sess, p, "ServerboundSpectatorActionPacket", err, remaining) || remaining != 0 {
		return
	}
	if sess.ver.Protocol == ProtocolVersion && !sess.clientTerrainReady() {
		return
	}
	if sess.mode() == GameModeSpectator && !sess.dead {
		sess.recordPlayerAction()
	}
	s.applySpectatorSelectionOwned(sess, selection)
}

// handleTeleportToEntity follows the UUID target, including loaded non-player
// entities. Measured in 26.2 ServerGamePacketListenerImpl: spectator-only,
// across dimensions, copying both position and look direction.
func (s *Server) handleTeleportToEntity(sess *Session, p protocol.Packet) {
	if !s.checkFixedPlayBody(sess, p, "ServerboundTeleportToEntityPacket", 16) {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	id, err := r.UUID()
	if err != nil {
		return
	}
	if sess.mode() != GameModeSpectator {
		return
	}
	var x, y, z float64
	var yaw, pitch float32
	var dim string
	for _, target := range s.activePlayersOwned() {
		if target.profile().UUID == id {
			pose := target.position()
			x, y, z, yaw, pitch = pose.X, pose.Y, pose.Z, pose.Yaw, pose.Pitch
			dim = target.physicalDimName()
			break
		}
	}
	if dim == "" {
		for _, e := range s.entities.All() {
			if e.UUID == id && !e.Dormant && e.Type != mustEntityType("player") {
				x, y, z, yaw, pitch, dim = e.X, e.Y, e.Z, e.Yaw, e.Pitch, e.Dim
				break
			}
		}
	}
	if dim == "" {
		return
	}
	var dst *dimension
	if dim != sess.dimName() {
		dst = s.dims[dim]
		if dst == nil {
			return
		}
	}
	s.resetSpectatorCameraOwned(sess)
	if dst != nil {
		s.changeDimensionFacing(sess, dst, x, y, z, yaw, pitch, false, 0)
		return
	}
	s.teleportPlayerRot(sess.getName(), x, y, z, yaw, pitch)
}

// sessionByUUID finds an online session by profile UUID.
func (s *Server) sessionByUUID(id [16]byte) *Session {
	var found *Session
	s.sessions.Range(func(_, v any) bool {
		sess, ok := v.(*Session)
		if !ok {
			return true
		}
		if sess.getUUID() == id {
			found = sess
			return false
		}
		return true
	})
	return found
}

// handlePlaceRecipe places the ingredients of a recipe into the open
// crafting grid, which is what clicking a recipe in the recipe book
// does. The recipe id is the network id from Recipe Book Add.
func (s *Server) handlePlaceRecipe(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	windowID, err := r.VarInt()
	var recipeID int32
	var makeAll bool
	if err == nil {
		recipeID, err = r.VarInt()
	}
	if err == nil {
		makeAll, err = readPlayBool(r, sess.ver.Protocol)
	}
	remaining := r.Remaining()
	if !s.checkDecodedPlayBody(sess, p, "ServerboundPlaceRecipePacket", err, remaining) || err != nil || remaining != 0 {
		return
	}
	sess.recordPlayerAction()
	profile, err := sess.javaProfile()
	if err != nil {
		return
	}
	canonical, ok := profile.recipeCanonicalIndex(recipeID)
	if !ok {
		return
	}
	if sess.ver.Protocol == ProtocolVersion {
		sess.recipesMu.Lock()
		known := sess.unlockedRecipes[int(canonical)]
		sess.recipesMu.Unlock()
		if !known || sess.mode() == GameModeSpectator {
			return
		}
	}
	s.placeRecipe(sess, windowID, int32(canonical), recipeID, makeAll)
}

// entityTypeNameOr renders an entity type id as its registry name.
func entityTypeNameOr(id int32) string {
	if name, ok := EntityTypeName(id); ok {
		return name
	}
	return "minecraft:unknown"
}

// writeBookTitle normalises a book title to vanilla's 32-character cap.
func writeBookTitle(title string) string {
	title = strings.TrimSpace(title)
	if len(title) > 32 {
		title = title[:32]
	}
	return title
}
