package server

import (
	_ "embed"
	"sort"
	"time"

	"mc-go/internal/protocol"
)

// Vanilla-ordered join burst encoders. Field shapes follow the 776
// protocol docs; TestJoinBurstSequence compares the resulting packet
// order with the real server.

// sendSetHeldSlot syncs the selected hotbar slot.
func (s *Server) sendSetHeldSlot(sess *Session, slot int32) error {
	var b protocol.Buffer
	b.VarInt(slot)
	return sess.write(sess.ids().PlaySetHeldItemCB, b.Bytes())
}

//go:embed testdata/vanilla-26.2/play/update_recipes.bin
var updateRecipesBody []byte

// sendUpdateRecipes sends the recipe registry: the seven property sets
// (furnace, smoker, blast furnace and campfire inputs, smithing base,
// addition and template) and the 319 stonecutting recipes, captured
// from a default live 26.2 server and served verbatim like the
// configuration registries. The registry is static per version (mc-go
// has no data-pack reload), and TestRecipeBurstParity compares the
// bytes against the live server on every run. The furnace_input set
// decodes to exactly the data pack's smelting inputs, which is the
// check the capture is the default registry and not server state.
func (s *Server) sendUpdateRecipes(sess *Session) error {
	profile, err := sess.javaProfile()
	if err != nil {
		return err
	}
	if profile.version.Protocol == 775 {
		if _, err = load775RecipeAssets(); err != nil {
			return err
		}
		return sess.write(sess.ids().PlayUpdateRecipes, java775UpdateRecipes)
	}
	return sess.write(sess.ids().PlayUpdateRecipes, updateRecipesBody)
}

// sendEntityEvent triggers one entity status animation/event.
func (s *Server) sendEntityEvent(sess *Session, eid int32, status byte) error {
	var b protocol.Buffer
	b.Int(eid)
	b.Byte(status)
	return sess.write(sess.ids().PlayEntityEvent, b.Bytes())
}

// Command-node flags: type in the low two bits (0 root, 1 literal,
// 2 argument), 0x04 executable, 0x08 redirect, 0x10 suggestions,
// 0x20 restricted.
const (
	cmdNodeLiteral     = 0x01
	cmdNodeArgument    = 0x02
	cmdNodeExecutable  = 0x04
	cmdNodeRedirect    = 0x08
	cmdNodeSuggestions = 0x10
	cmdNodeRestricted  = 0x20
)

// sendCommands advertises registered literals and signable message arguments.
// The client uses the argument nodes to choose signed command framing.
func (s *Server) sendCommands(sess *Session) error {
	// The tree carries only the commands the player's level may run —
	// vanilla builds the client the same filtered view.
	level := sess.opLevel()
	all := s.helpNames()
	names := all[:0]
	for _, n := range all {
		if commandLevel(n) <= level {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if cached, ok := s.cachedCommandsBody(sess.ver.Protocol, level, names); ok {
		return sess.write(sess.ids().PlayCommands, cached)
	}

	nodeCount := int32(len(names) + 1)
	var messageParser, entityParser int32
	var subtrees map[string]commandRootEncoding
	var subtreeNodes [][]byte
	arguments := make(map[string]int32)
	roots := make(map[string]int32)
	if sess.ver.Protocol == ProtocolVersion {
		profile, err := sess.javaProfile()
		if err != nil {
			return err
		}
		messageParser, err = profile.builtinRegistryID("minecraft:command_argument_type", "minecraft:message")
		if err != nil {
			return err
		}
		for i, name := range names {
			switch name {
			case "me", "say", "teammsg":
				arguments[name] = nodeCount
				nodeCount++
			case "msg":
				entityParser, err = profile.builtinRegistryID("minecraft:command_argument_type", "minecraft:entity")
				if err != nil {
					return err
				}
				arguments[name] = nodeCount
				nodeCount += 2
			}
			roots[name] = int32(i + 1)
		}
		subtrees = make(map[string]commandRootEncoding)
		for _, name := range names {
			flags, branches := knownCommandBranches(name, level)
			if flags == 0 {
				continue
			}
			children, nodes, err := encodeCommandBranches(profile, nodeCount, roots, branches)
			if err != nil {
				return err
			}
			subtrees[name] = commandRootEncoding{flags: flags, children: children}
			subtreeNodes = append(subtreeNodes, nodes...)
			nodeCount += int32(len(nodes))
		}
	}
	var b protocol.Buffer
	b.VarInt(nodeCount)
	// Root node.
	b.Byte(0)
	b.VarInt(int32(len(names)))
	for i := range names {
		b.VarInt(int32(i + 1))
	}
	for _, name := range names {
		var redirect int32
		switch name {
		case "tell", "w":
			redirect = roots["msg"]
		case "tm":
			redirect = roots["teammsg"]
		case "tp":
			redirect = roots["teleport"]
		case "xp":
			redirect = roots["experience"]
		}
		subtree, hasSubtree := subtrees[name]
		switch {
		case hasSubtree:
			b.Byte(subtree.flags)
			writeCommandChildren(&b, subtree.children)
		case arguments[name] != 0:
			flags := byte(cmdNodeLiteral)
			if name == "say" {
				flags |= cmdNodeRestricted
			}
			b.Byte(flags)
			b.VarInt(1)
			b.VarInt(arguments[name])
		case redirect != 0:
			flags := byte(cmdNodeLiteral | cmdNodeRedirect)
			if name == "tp" || name == "xp" {
				flags |= cmdNodeRestricted
			}
			b.Byte(flags)
			b.VarInt(0)
			b.VarInt(redirect)
		default:
			b.Byte(cmdNodeLiteral | cmdNodeExecutable)
			b.VarInt(0)
		}
		b.String(name)
	}
	for _, name := range names {
		node := arguments[name]
		if node == 0 {
			continue
		}
		argumentName := "message"
		switch name {
		case "me":
			argumentName = "action"
		case "msg":
			b.Byte(cmdNodeArgument)
			b.VarInt(1)
			b.VarInt(node + 1)
			b.String("targets")
			b.VarInt(entityParser)
			b.Byte(0x02) // players only, multiple targets allowed
		}
		writeMessageCommandArgument(&b, argumentName, messageParser)
	}
	for _, body := range subtreeNodes {
		b.Raw(body)
	}
	b.VarInt(0) // root index
	body := b.Bytes()
	s.storeCommandsBody(sess.ver.Protocol, level, names, body)
	return sess.write(sess.ids().PlayCommands, body)
}

func writeMessageCommandArgument(b *protocol.Buffer, name string, parser int32) {
	b.Byte(cmdNodeArgument | cmdNodeExecutable)
	b.VarInt(0)
	b.String(name)
	b.VarInt(parser)
}

// sendRecipeBookSettings syncs the recipe book UI toggles — the
// restored per-category open/filtering flags for a returning player.
func (s *Server) sendRecipeBookSettings(sess *Session) error {
	return s.sendRecipeBookSettingsFor(sess)
}

// sendRecipeBookAdd replaces the client book with the known recipes.
// Returning players retain highlights for unseen recipes without replaying
// their toasts.
func (s *Server) sendRecipeBookAdd(sess *Session) error {
	type bookEntry struct {
		index int
		flags byte
	}
	sess.recipesMu.Lock()
	book := make([]bookEntry, 0, len(sess.unlockedRecipes))
	for idx := range sess.unlockedRecipes {
		entry := bookEntry{index: idx}
		if sess.ver.Protocol == ProtocolVersion && !sess.seenRecipes[int32(idx)] {
			entry.flags = 2
		}
		book = append(book, entry)
	}
	sess.recipesMu.Unlock()
	sort.Slice(book, func(i, j int) bool { return book[i].index < book[j].index })
	var b, entries protocol.Buffer
	n := 0
	for _, entry := range book {
		n += recipeEntryForSession(sess, &entries, entry.index, entry.flags)
	}
	b.VarInt(int32(n))
	b.Raw(entries.Bytes())
	b.Bool(true)
	return sess.write(sess.ids().PlayRecipeBookAdd, b.Bytes())
}

//go:embed testdata/vanilla-26.2/play/recipe_book_unlock.bin
var recipeBookUnlock []byte

// sendRecipeBookUnlock syncs the fresh-spawn recipe unlock: the single
// crafting_table entry (display id 318), captured from a default live
// 26.2 server and served verbatim. Revoking the recipe leaves its
// advancement complete, so reconnecting does not earn it again.
func (s *Server) sendRecipeBookUnlock(sess *Session) error {
	// This captured unlock is the built-in advancement reward. A pack replacing
	// that advancement supplies its own rewards and trigger timing instead.
	if s.customAdvancement(advCraftingTable) || sess.pendingAdv[advCraftingTable].Done {
		return nil
	}
	if idx, ok := recipeIndex["crafting_table"]; ok {
		sess.recipesMu.Lock()
		known := sess.unlockedRecipes[idx]
		sess.recipesMu.Unlock()
		if known {
			return nil
		}
	}
	sess.markRecipesUnlocked("crafting_table")
	profile, err := sess.javaProfile()
	if err != nil {
		return err
	}
	if profile.version.Protocol == 775 {
		index := recipeIndex["crafting_table"]
		var entries, body protocol.Buffer
		count := recipeEntryForSession(sess, &entries, index, 2)
		body.VarInt(int32(count))
		body.Raw(entries.Bytes())
		body.Bool(false)
		return sess.write(sess.ids().PlayRecipeBookAdd, body.Bytes())
	}
	return sess.write(sess.ids().PlayRecipeBookAdd, recipeBookUnlock)
}

// sendServerData sends the MOTD and optional PNG icon.
func (s *Server) sendServerData(sess *Session) error {
	var b protocol.Buffer
	b.Raw(textComponentContent(s.MOTD))
	icon := s.serverIconPNG
	include := len(icon) > 0 && b.Len()+len(icon)+7 <= protocol.MaxPacketLen
	b.Bool(include)
	if include {
		b.VarInt(int32(len(icon)))
		b.Raw(icon)
	}
	return sess.write(sess.ids().PlayServerData, b.Bytes())
}

// sendLevelInfo synchronizes level state and starts the client's chunk wait.
func (s *Server) sendLevelInfo(sess *Session) error {
	if err := s.sendInitializeBorder(sess); err != nil {
		return err
	}
	if err := s.sendUpdateTime(sess); err != nil {
		return err
	}
	if err := s.sendDefaultSpawn(sess); err != nil {
		return err
	}
	if err := s.sendWeatherState(sess); err != nil {
		return err
	}
	if err := s.sendGameEvent(sess, 13, 0); err != nil {
		return err
	}
	if err := s.sendTickingState(sess); err != nil {
		return err
	}
	s.clock.mu.Lock()
	step := int32(s.clock.stepRemain)
	s.clock.mu.Unlock()
	return s.sendTickingStep(sess, step)
}

// sendInitializeBorder sends the player's dimension border and warnings.
func (s *Server) sendInitializeBorder(sess *Session) error {
	bd := s.borderFor(sess.dimName())
	var b protocol.Buffer
	b.Double(bd.centerX)
	b.Double(bd.centerZ)
	b.Double(bd.size)
	b.Double(bd.targetSize())
	b.VarLong(bd.lerp.remaining)
	b.VarInt(maxBorderCoordinate) // portal teleport boundary
	b.VarInt(bd.warnBlocks)
	b.VarInt(bd.warnTimeTicks)
	return sess.write(sess.ids().PlayInitializeBorder, b.Bytes())
}

// sendUpdateTime projects world age plus both independently stored builtin
// clocks (overworld id0, the_end id1). Fractions and effective rates belong
// to each clock; the End total can differ from world age after an edit.
func (s *Server) sendUpdateTime(sess *Session) error {
	return sess.write(sess.ids().PlayUpdateTime, s.updateTimeBody())
}

// updateTimeBody builds the join-time Update Time body.
func (s *Server) updateTimeBody() []byte { return s.worldClockSyncBody([]int32{0, 1}) }

// updateTimeTickBody builds the clockless periodic Update Time: the
// world age with no clock entries, which is what the real server
// broadcasts once per second (9 bytes, age advancing 20 ticks a
// second).
func (s *Server) updateTimeTickBody() []byte {
	var b protocol.Buffer
	b.Long(s.worldAgeTicks())
	b.VarInt(0)
	return b.Bytes()
}

// updateTimeSetBody builds the /time set and /time add broadcast: the
// world age with the single day clock (id 0) at the new day time.
func (s *Server) updateTimeSetBody(day int64) []byte {
	advance := s.gameRuleBool("minecraft:advance_time")
	s.clock.mu.Lock()
	age := s.clock.count + s.clock.base
	state := s.clock.dayState
	s.clock.mu.Unlock()
	state.partial = 0
	return worldClockPacket(age, []int32{0}, [2]int64{day, 0}, [2]worldClockState{state, {}}, advance)
}

// broadcastUpdateTime pushes the clockless tick to every play-stage
// session: the once-a-second sync.
func (s *Server) broadcastUpdateTime() {
	s.broadcastUpdateTimeBody(s.updateTimeTickBody())
}

func (s *Server) tickDefaultTimeSyncOwned() {
	if s.TimeSyncEvery != 0 || !s.ticking.Load() {
		return
	}
	s.defaultTimeSyncTicks++
	if s.defaultTimeSyncTicks == 20 {
		s.defaultTimeSyncTicks = 0
		s.sendPeriodicAgeToProfile(true)
	}
}

func (s *Server) sendPeriodicAgeToProfile(latest bool) {
	body := s.updateTimeTickBody()
	s.sessions.Range(func(_, value any) bool {
		sess := value.(*Session)
		if sess.state.Load() == StatePlay && (sess.ver.Protocol == ProtocolVersion) == latest {
			_ = sess.write(sess.ids().PlayUpdateTime, body)
		}
		return true
	})
}

// broadcastTimeSet pushes a /time set/add day change to every
// play-stage session.
func (s *Server) broadcastTimeSet(day int64) {
	s.broadcastUpdateTimeBody(s.updateTimeSetBody(day))
}

// broadcastUpdateTimeBody fans one Update Time body out to every
// play-stage session.
func (s *Server) broadcastUpdateTimeBody(body []byte) {
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() == StatePlay {
			_ = sess.write(sess.ids().PlayUpdateTime, body)
		}
		return true
	})
}

// sendDefaultSpawn sends the effective record on join and respawn.
func (s *Server) sendDefaultSpawn(sess *Session) error {
	spawn := s.effectiveDefaultSpawnOwned()
	return sess.write(sess.ids().PlayDefaultSpawn, encodeDefaultSpawn(spawn.dimension, spawn.pos, spawn.yaw, spawn.pitch))
}

func encodeDefaultSpawn(dim string, pos [3]int, yaw, pitch float32) []byte {
	var b protocol.Buffer
	b.String(dim)
	b.Position(int32(pos[0]), int32(pos[1]), int32(pos[2]))
	b.Float(yaw)
	b.Float(pitch)
	return b.Bytes()
}

// sendGameEvent emits one game event; 13 starts the client's chunk
// wait, which vanilla sends after clearing the level.
func (s *Server) sendGameEvent(sess *Session, event byte, value float32) error {
	var b protocol.Buffer
	b.Byte(event)
	b.Float(value)
	return sess.write(sess.ids().PlayGameEvent, b.Bytes())
}

// sendTickingState syncs the server tick rate and frozen flag, the
// ClientboundTickingStatePacket fields.
func (s *Server) sendTickingState(sess *Session) error {
	var b protocol.Buffer
	b.Float(float32(s.clock.tickRate()))
	b.Bool(s.clock.isFrozen())
	return sess.write(sess.ids().PlayTickingState, b.Bytes())
}

// broadcastTickingState refreshes every play-stage client's ticking
// state — ServerTickRateManager.updateStateToClients, which fires on
// every setFrozen/setTickRate call, changed value or not.
func (s *Server) broadcastTickingState() {
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay {
			return true
		}
		_ = s.sendTickingState(sess)
		return true
	})
}

// sendTickingStep syncs the tick freeze step counter.
func (s *Server) sendTickingStep(sess *Session, step int32) error {
	var b protocol.Buffer
	b.VarInt(step)
	return sess.write(sess.ids().PlayTickingStep, b.Bytes())
}

// broadcastTickingStep refreshes every play-stage client's owed-step
// counter — ServerTickRateManager.updateStepTicks, sent when a step
// request lands or a step is stopped.
func (s *Server) broadcastTickingStep(step int32) {
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay {
			return true
		}
		_ = s.sendTickingStep(sess, step)
		return true
	})
}

func appendPlayerScoreMeta(b *protocol.Buffer, score int32) {
	b.Byte(18)  // player personal score
	b.VarInt(1) // signed VarInt serializer
	b.VarInt(score)
}

func encodePlayerScoreMeta(score int32) []byte {
	var b protocol.Buffer
	appendPlayerScoreMeta(&b, score)
	b.Byte(0xFF)
	return b.Bytes()
}

func (s *Server) sendPlayerScoreMetadata(sess *Session) error {
	var b protocol.Buffer
	b.VarInt(sess.entityID.Load())
	appendPlayerScoreMeta(&b, sess.personalScore)
	b.Byte(0xFF)
	return sess.writeMetadata776(mustEntityType("player"), b.Bytes())
}

// sendJoinPlayerMetadata publishes the player's restored metadata before health sync.
func (s *Server) sendJoinPlayerMetadata(sess *Session, player *Entity) error {
	var b protocol.Buffer
	b.VarInt(player.ID)
	if sess.fallFlying {
		flags := playerSharedFlags(sess)
		sess.sharedFlags.Store(uint32(flags))
		b.Byte(0) // index: shared flags
		b.Byte(0) // serializer: Byte
		b.Byte(flags)
	}
	if sess.airSupply != defaultAirSupply {
		appendPlayerAirSupplyMeta(&b, sess.airSupply)
	}
	entityNoGravityPack(&b, player)
	if player.TicksFrozen > 0 {
		appendPlayerFrozenTicksMeta(&b, player.TicksFrozen)
		player.metaSent.frozen = player.TicksFrozen
	}
	b.Byte(9) // index: living entity health
	b.Byte(3) // serializer: Float
	b.Float(sess.health)
	sess.hasTrackedHealth = true
	sess.trackedHealth = sess.health
	sess.embedded.writeChange(&b, 0)
	sess.trackedArrows = sess.embedded.count
	if sess.absorb != 0 {
		b.Byte(17) // index: player absorption
		b.Byte(3)  // serializer: Float
		b.Float(sess.absorb)
	}
	if sess.personalScore != 0 {
		appendPlayerScoreMeta(&b, sess.personalScore)
	}
	b.Byte(0xFF) // metadata terminator
	return sess.writeMetadata776(mustEntityType("player"), b.Bytes())
}

// sendSetExperience syncs the XP bar, level, and total.
func (s *Server) sendSetExperience(sess *Session, bar float32, level, total int32) error {
	s.criteriaFeed(sess, "xp", "level")
	var b protocol.Buffer
	b.Float(bar)
	b.VarInt(level)
	b.VarInt(total)
	return sess.write(sess.ids().PlaySetExperience, b.Bytes())
}

// sendSetHealth syncs health, food level, and saturation.
func (s *Server) sendSetHealth(sess *Session, health float32, food int32, saturation float32) error {
	s.criteriaFeed(sess, "health", "food")
	var b protocol.Buffer
	b.Float(health)
	b.VarInt(food)
	b.Float(saturation)
	return sess.write(sess.ids().PlaySetHealth, b.Bytes())
}

//go:embed testdata/vanilla-26.2/play/advancements.bin
var advancementsBody []byte

// The Update Advancements capture is static except for one field: the
// award timestamp of the crafting_table criterion, a big-endian long at
// these offsets. Measured layout of the 275 bytes: reset, the two
// recipe advancement definitions, remove-count, then the progress map
// (recipes/root locked on impossible; crafting_table with
// unlock_right_away achieved and has_the_recipe locked), then show.
// Only the progress entry order varies per boot, so the timestamp sits
// at one fixed offset in this capture; buildAdvancements splices the
// live time in and advancementSplitTest pins the splice.
const (
	advancementTimeAt = 250
	advancementTimeLn = 8
)

// buildAdvancements returns the fresh-join advancement sync with the
// criterion award time set to nowMillis, matching vanilla's invariant
// that a fresh player's recipe advancements date from the join.
func buildAdvancements(nowMillis int64) []byte {
	var b protocol.Buffer
	b.Raw(advancementsBody[:advancementTimeAt])
	b.Long(nowMillis)
	b.Raw(advancementsBody[advancementTimeAt+advancementTimeLn:])
	return b.Bytes()
}

// sendUpdateAdvancements publishes the initial advancement tree.
func (s *Server) sendUpdateAdvancements(sess *Session) error {
	now := time.Now().UnixMilli()
	returning := sess.initAdvancements(now)
	if s.hasStartupAdvancementOverride() {
		// The first player flush builds this server's definitions/progress and
		// carries reset=true; never send the incompatible captured startup state.
		return nil
	}
	if returning {
		// Deliver saved completion as part of the reset so the client
		// only shows toasts for advancements earned after joining.
		return s.flushAdvancements(sess)
	}
	return sess.write(sess.ids().PlayUpdateAdvance, buildAdvancements(now))
}
