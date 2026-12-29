package server

import (
	"sort"

	"mc-go/internal/protocol"
)

// Tab-list action bits, clean-room from the public 26.1.2 spec:
// enum order ADD_PLAYER, INITIALIZE_CHAT, UPDATE_GAME_MODE,
// UPDATE_LISTED, UPDATE_LATENCY, UPDATE_DISPLAY_NAME,
// UPDATE_LIST_PRIORITY, UPDATE_HAT.
const (
	infoAdd      = 0x01
	infoChat     = 0x02
	infoGamemode = 0x04
	infoListed   = 0x08
	infoLatency  = 0x10
	infoName     = 0x20
	infoPriority = 0x40
	infoHat      = 0x80
)

// infoActions is the full presence set vanilla sends: identity, chat
// key state, gamemode, listed flag, ping, display name, priority, hat.
const infoActions = infoAdd | infoChat | infoGamemode | infoListed |
	infoLatency | infoName | infoPriority | infoHat

// playerEntry is one tab-list row.
type playerEntry struct {
	uuid     [16]byte
	name     string
	props    []profileProperty
	gamemode int32
	listed   bool
	latency  int32
	chat     *chatSessionKey
	display  []byte
	priority int32
	hat      bool
}

// encodePlayerInfoGamemode builds a gamemode-only Player Info Update:
// just the UPDATE_GAME_MODE bit, then per entry UUID plus gamemode.
// Vanilla sends one of these to every player, target included, when
// someone's mode changes.
func encodePlayerInfoGamemode(uuid [16]byte, gamemode int32) []byte {
	var b protocol.Buffer
	b.Byte(infoGamemode)
	b.VarInt(1)
	b.UUID(uuid)
	b.VarInt(gamemode)
	return b.Bytes()
}

// broadcastPlayerInfoGamemode reports a mode change to every
// play-stage session, the changed player included: the differential
// test caught the target's own copy on both self and remote switches.
func (s *Server) broadcastPlayerInfoGamemode(sess *Session) {
	s.broadcastPlayerInfoUpdate(encodePlayerInfoGamemode(sess.getUUID(), int32(sess.mode())))
}

func (s *Server) broadcastPlayerInfoUpdate(body []byte) {
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay {
			return true
		}
		_ = other.write(other.ids().PlayPlayerInfoUpd, body)
		return true
	})
}

// encodePlayerInfoAdd builds a Player Info Update body: Byte actions,
// VarInt entry count, then each UUID and fields in action order.
func encodePlayerInfoAdd(entries []playerEntry) []byte {
	var b protocol.Buffer
	b.Grow(8 + len(entries)*48)
	b.Byte(infoActions)
	b.VarInt(int32(len(entries)))
	for _, e := range entries {
		b.UUID(e.uuid)
		b.String(e.name)
		writeProfileProperties(&b, e.props)
		writePlayerInfoChat(&b, e.chat)
		b.VarInt(e.gamemode)
		b.Bool(e.listed)
		b.VarInt(e.latency)
		writePlayerInfoDisplay(&b, e.display, e.priority)
		b.Bool(e.hat)
	}
	return b.Bytes()
}

func writePlayerInfoChat(body *protocol.Buffer, key *chatSessionKey) {
	body.Bool(key != nil)
	if key == nil {
		return
	}
	body.UUID(key.UUID)
	body.Long(key.ExpiresAt)
	body.VarInt(int32(len(key.PublicKey)))
	body.Raw(key.PublicKey)
	body.VarInt(int32(len(key.Signature)))
	body.Raw(key.Signature)
}

func (s *Server) broadcastPlayerInfoChat(sess *Session) {
	var body protocol.Buffer
	body.Byte(infoChat)
	body.VarInt(1)
	body.UUID(sess.getUUID())
	writePlayerInfoChat(&body, sess.chatSession)
	s.broadcastPlayerInfoUpdate(body.Bytes())
}

func (s *Server) broadcastPlayerInfoHat(sess *Session, visible bool) {
	var body protocol.Buffer
	body.Byte(infoHat)
	body.VarInt(1)
	body.UUID(sess.getUUID())
	body.Bool(visible)
	s.broadcastPlayerInfoUpdate(body.Bytes())
}

// encodePlayerInfoLatency builds a Player Info Update body carrying
// only the update-latency action (0x10).
func encodePlayerInfoLatency(entries []playerEntry) []byte {
	var b protocol.Buffer
	b.Grow(8 + len(entries)*20)
	b.Byte(infoLatency)
	b.VarInt(int32(len(entries)))
	for _, e := range entries {
		b.UUID(e.uuid)
		b.VarInt(e.latency)
	}
	return b.Bytes()
}

// playerLatencyTickOwned broadcasts all committed player latencies on the
// 601st server tick, in the order those players entered play.
func (s *Server) playerLatencyTickOwned() {
	s.playerLatencyTicks++
	if s.playerLatencyTicks <= 600 {
		return
	}
	s.playerLatencyTicks = 0
	players, ordered := s.admittedPlayersInOrderOwned()
	if !ordered {
		players = s.presencePlayersOwned()
		sort.Slice(players, func(i, j int) bool {
			return players[i].admissionRevision < players[j].admissionRevision
		})
	}
	if len(players) == 0 {
		return
	}
	entries := make([]playerEntry, 0, len(players))
	for _, player := range players {
		entry := playerEntry{uuid: player.profile().UUID}
		if player.java != nil {
			entry.latency = player.java.tabLatencyMS.Load()
		}
		entries = append(entries, entry)
	}
	body := encodePlayerInfoLatency(entries)
	for _, player := range players {
		if sess := player.java; sess != nil && sess.gameplayTickReady() {
			_ = sess.write(sess.ids().PlayPlayerInfoUpd, body)
		}
	}
}

// encodePlayerInfoRemove builds a Player Info Remove body: VarInt count
// + UUIDs.
func encodePlayerInfoRemove(uuids [][16]byte) []byte {
	var b protocol.Buffer
	b.VarInt(int32(len(uuids)))
	for _, u := range uuids {
		b.UUID(u)
	}
	return b.Bytes()
}

// selfEntry snapshots the session's own tab-list row.
func selfEntry(sess *Session) playerEntry {
	entry := playerEntry{
		uuid:     sess.getUUID(),
		name:     sess.getName(),
		props:    sess.profileProps,
		gamemode: int32(sess.mode()),
		listed:   true,
		latency:  sess.tabLatencyMS.Load(),
		hat:      sess.showsHat(),
	}
	if sess.ver.Protocol == ProtocolVersion {
		entry.chat = sess.chatSession
	}
	if view := sess.listPresentation; view != nil {
		entry.listed = view.listed
		entry.display = view.display
		entry.priority = view.priority
	}
	return entry
}

// othersEntries collects tab-list rows for every play-stage session
// except one (nil except collects all).
func (s *Server) othersEntries(except *Session) []playerEntry {
	var players []*playerRecord
	if except != nil && except.ver.Protocol == ProtocolVersion {
		if ordered, ok := s.admittedPlayersInOrderOwned(); ok {
			players = ordered
		} else {
			players = s.presencePlayersOwned()
			sort.SliceStable(players, func(i, j int) bool { return players[i].admissionRevision < players[j].admissionRevision })
		}
	} else {
		players = s.presencePlayersOwned()
	}
	out := make([]playerEntry, 0, len(players))
	for _, p := range players {
		if except != nil && p.profile() == except.playerRecord.profile() {
			continue // an exact-profile replacement must not list its old self
		}
		if p.java != nil {
			if p.java == except || p.java.state.Load() != StatePlay || p.java.getName() == "" {
				continue
			}
			out = append(out, selfEntry(p.java))
		} else {
			out = append(out, recordEntry(p))
		}
	}
	return out
}

func recordEntry(p *playerRecord) playerEntry {
	if p.java != nil {
		return selfEntry(p.java)
	}
	profile := p.profile()
	return playerEntry{uuid: profile.UUID, name: profile.Name, gamemode: int32(p.mode()), listed: true}
}

// presencePlayersOwned exposes only committed authoritative incarnations.
// Configuring or rejected Java sessions never become visible through transport
// tracking alone.
func (s *Server) presencePlayersOwned() []*playerRecord {
	return s.activePlayersOwned()
}

// announcePlayerPresenceOwned preserves Java's profile-before-player-spawn
// dependency. Neutral admission calls this only after publishing its record.
func (s *Server) announcePlayerPresenceOwned(p *playerRecord) {
	s.broadcastPlayerInfoAdd(p.java, []playerEntry{recordEntry(p)})
	if e, ok := s.playerRecordEntityOwned(p); ok {
		s.broadcastEntitySpawn(p.java, e)
	}
}

// Disconnect cleanup can precede retirement. Replacement and
// reconfiguration go straight to retirement. All three announce
// departure before removing the body from nearby viewers, once.
func (s *Server) withdrawPlayerBodyOwned(p *playerRecord) {
	if p.bodyWithdrawn {
		return
	}
	p.bodyWithdrawn = true
	if s.joinShutdown.disconnected.Load() {
		return
	}
	if p.java != nil {
		s.broadcastSystemChatComponent(component{color: "yellow", translate: "multiplayer.player.left", with: []any{playerChatComponent(p.java)}})
	}
	s.broadcastEntityRemoveIn(p.dimName(), p.java, []int32{p.entityID.Load()})
	s.wpRetireSource(p.entityID.Load())
}

// sendPlayerInfoTo sends rows for all existing players to one session.
func (s *Server) sendPlayerInfoTo(sess *Session) error {
	others := s.othersEntries(sess)
	if len(others) == 0 && sess.ver.Protocol != ProtocolVersion {
		return nil
	}
	if body := encodePlayerInfoAdd(others); len(body) <= maxPlayerInfoBody {
		return sess.write(sess.ids().PlayPlayerInfoUpd, body)
	}
	// Large custom display names can put the combined snapshot over the
	// frame limit. Keep the same row order and actions in separate frames.
	for _, entry := range others {
		if err := sess.write(sess.ids().PlayPlayerInfoUpd, encodePlayerInfoAdd([]playerEntry{entry})); err != nil {
			return err
		}
	}
	return nil
}

// broadcastPlayerInfoAdd announces rows to every play-stage session
// except one.
func (s *Server) broadcastPlayerInfoAdd(except *Session, entries []playerEntry) {
	if len(entries) == 0 {
		return
	}
	body := encodePlayerInfoAdd(entries)
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess == except || sess.state.Load() != StatePlay {
			return true
		}
		_ = sess.write(sess.ids().PlayPlayerInfoUpd, body)
		return true
	})
}

// broadcastPlayerInfoRemove drops uuids from every play-stage session's
// tab list.
func (s *Server) broadcastPlayerInfoRemove(uuids [][16]byte) {
	if len(uuids) == 0 {
		return
	}
	body := encodePlayerInfoRemove(uuids)
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay {
			return true
		}
		_ = sess.write(sess.ids().PlayPlayerInfoRem, body)
		return true
	})
}
