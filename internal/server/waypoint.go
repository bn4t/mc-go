// Locator-bar waypoints: the tracked_waypoint (0x8A) emit layer, modelled
// on vanilla's ServerWaypointManager + WaypointTransmitter connections.
//
// Wire layout (measured on 26.2 + ClientboundTrackedWaypointPacket):
//
//	TRACK   op 0: Either[UUID,String] identifier, Icon, waypoint type+contents
//	UNTRACK op 1: identifier, default icon, empty location
//	UPDATE  op 2: identifier, Icon, waypoint type+contents
//	identifier: bool(1)=UUID + 16 bytes for entity transmitters
//	Icon: ResourceLocation style string + optional three-byte RGB color
//	waypoint type: 0 empty, 1 VEC3I (x,y,z VarInts), 2 CHUNK (cx,cz VarInts),
//	3 AZIMUTH (float32 angle radians)
//
// Mechanics (javap on ServerWaypointManager / WaypointTransmitter /
// Entity{Block,Chunk,Azimuth}Connection):
//   - Every ServerPlayer is a receiver (gamerule locator_bar) and every
//     LivingEntity with waypoint_transmit_range > 0 is a transmitter
//     (players: 6e7; mobs: 0 unless overridden).
//   - createConnection: skip self, receiver-with-locatorBar-off,
//     source.firstTick, and doesSourceIgnoreReceiver; then the kind is
//     AZIMUTH when distance > 332, CHUNK when the source chunk is outside
//     the receiver's chunk-tracking view, else VEC3I.
//   - The tracking view is centred on the receiver's chunk with radius
//     clamp(requestedViewDistance, 2, serverViewDistance); a source chunk is
//     visible while chessboard distance <= radius (measured: chunks <=2
//     around the receiver emit VEC3I at view radius 2, chunk 3 emits CHUNK).
//   - doesSourceIgnoreReceiver: receiver spectator -> visible; else ignored
//     when the source is a spectator, the receiver is an indirect
//     passenger of the source, or distance >= min(transmit,receive).
//   - updateConnection each tick: !broken -> update() (UPDATE emit when the
//     kind's contents moved); broken -> remake (TRACK) or disconnect
//     (UNTRACK + drop).
//   - isBroken: VEC3I conn: manhattan(lastPos, source.blockPos) > 1, or
//     ignore. CHUNK conn: chessboard(lastChunk, source.chunk) > 1, or
//     ignore, or the STORED lastChunk turned visible. AZIMUTH conn:
//     ignore, or source chunk visible, or distance <= 332.
//   - Emitted angle = atan2(diff.x, -diff.z) with diff = receiver - source;
//     updates emit once |angle - last| > 0.008726646 rad (0.5 deg).
package server

import (
	"encoding/binary"
	"fmt"
	"math"

	"mc-go/internal/protocol"
)

// Waypoint connection kinds — TrackedWaypoint$Type ordinals on the wire.
const (
	wpKindEmpty   = 0
	wpKindVec3i   = 1
	wpKindChunk   = 2
	wpKindAzimuth = 3
)

const (
	// wpAzimuthDist is WaypointTransmitter.isReallyFar's 332-block bound.
	wpAzimuthDist = 332.0
	// wpAzimuthEpsilon is EntityAzimuthConnection's 0.5-degree emit gate.
	wpAzimuthEpsilon = 0.008726646
)

// wpConn is one WaypointTransmitter$Connection on a receiver session.
type wpConn struct {
	kind      int32
	uuid      [16]byte // source identifier — UNTRACK needs it post-death
	style     string
	hasColor  bool
	color     int32
	lastPos   [3]int32 // vec3i kind: last emitted blockPos
	lastChunk [2]int32 // chunk kind: last emitted chunkPos
	lastAngle float32  // azimuth kind: last emitted angle
}

// wpSource is a snapshot of one transmitter for one tick's decisions.
type wpSource struct {
	id        int32
	uuid      [16]byte
	pos       [3]float64
	blockPos  [3]int32
	chunk     [2]int32
	transmit  float64 // effective waypoint_transmit_range
	spectator bool
	firstTick bool
	passenger bool // receiver is an indirect passenger of this source
	alive     bool // resolved source exists this tick
}

// waypointTickStep is ServerWaypointManager.updatePlayer fan-out: once per
// level tick every receiver's connection table is walked — existing
// connections update-or-remake, and every transmitter not yet connected
// gets a createConnection try. Vanilla splits this into a per-player
// updatePlayer and a per-transmitter updateWaypoint; one receiver-side
// pass produces the same packets.
func (s *Server) waypointTickStep() {
	for _, e := range s.entities.advanceWaypointSources() {
		s.wpRemakeConnections(e)
	}
	if !s.gameRuleBool("minecraft:locator_bar") {
		s.wpStationary = nil
		return
	}
	if s.wpMotionCurrent() {
		return
	}
	var views []wpView
	s.sessions.Range(func(_, v any) bool {
		r := v.(*Session)
		if r.state.Load() == StatePlay && r.entityID.Load() != 0 {
			views = append(views, s.wpViewOf(r))
		}
		return true
	})
	if len(views) == 0 {
		s.wpStationary = nil
		return
	}
	frame := s.captureWaypointFrame()
	if s.wpMotion != nil && s.wpReuseFrame(views, &frame) {
		return
	}
	if s.wpStationaryStep(views, &frame) {
		return
	}
	// One receiver owns all of its waypoint transitions and outbound
	// writes for this phase. The owner joins before the next world change.
	s.simulationRanges(len(views), 16, func(first, last int) {
		for i := first; i < last; i++ {
			s.refreshWaypointFrame(&frame, &views[i])
		}
	})
	if s.wpDemand {
		s.wpDemand = false
		s.wpBuildMotion(views, &frame)
	}
}

// waypointUpdatePlayer is ServerWaypointManager.updatePlayer for one
// receiver: connections first (updateConnection), then not-yet-connected
// transmitters (createConnection).
func (s *Server) waypointUpdatePlayer(r *Session) { s.wpVisitPlayer(r, false) }

func (s *Server) wpVisitPlayer(r *Session, replace bool) {
	s.wpInvalidateFrame(r.entityID.Load())
	if r.entityID.Load() == 0 || !s.wpLocatorBar(r) {
		return
	}
	view := s.wpViewOf(r)
	r.wpMu.Lock()
	defer r.wpMu.Unlock()
	// Existing connections.
	for srcID, conn := range r.wpConns {
		if replace {
			if e, ok := s.entities.GetPtr(srcID); ok {
				s.wpRemakeFor(r, e)
				continue
			}
		}
		src := s.wpResolve(srcID, r)
		if !src.alive {
			// untrackWaypoint: connection drop + UNTRACK.
			s.wpSend(r, wpEncodeOp(1, conn))
			delete(r.wpConns, srcID)
			continue
		}
		s.wpRefresh(&view, src, conn, nil, false)
	}
	// Transmitters not yet connected.
	for _, src := range s.wpTransmitters(r) {
		s.wpRefresh(&view, src, nil, nil, false)
	}
}

// Command teleports and accepted movements reach the locator bar
// even when the level is frozen. Each receiver has its own connection
// type and remembers the last value sent for that source.
func (s *Server) waypointPlayerMoved(p *Session) {
	s.refreshMovementWaypoints(p, true)
}

func (s *Server) refreshMovementWaypoints(p *Session, moved bool) {
	if p.ver.Protocol != ProtocolVersion || !p.active.Load() || !s.wpLocatorBar(p) {
		return
	}
	e, ok := s.entities.GetPtr(p.entityID.Load())
	if !ok {
		return
	}

	if s.wpMover == p {
		s.wpDemand = true
		if s.wpMotion != nil && s.wpVisitMovement(p, e, moved) {
			return
		}
	}
	if moved {
		s.wpMoveSource(e, nil)
	}
	if s.mobAttr(e, "player", "waypoint_receive_range", 0) > 0 {
		s.waypointUpdatePlayer(p)
	}
}

// Movement temporarily changes the source seen by observers. The
// accepted client position remains the basis of the next frame.
func (s *Server) wpMoveSource(e *Entity, at *[3]float64) {
	s.wpInvalidateFrame(0)
	src := s.wpSourceOf(e, nil)
	if src.transmit <= 0 || !s.gameRuleBool("minecraft:locator_bar") {
		return
	}
	if at != nil {
		src.setPos(*at)
	}
	s.sessions.Range(func(_, v any) bool {
		r := v.(*Session)
		if r.entityID.Load() == e.ID || !r.active.Load() || r.state.Load() != StatePlay || r.dimName() != e.Dim {
			return true
		}
		forViewer := src
		if len(e.Passengers) > 0 {
			forViewer.passenger = s.wpSourceOf(e, r).passenger
		}
		view := s.wpViewOf(r)
		r.wpMu.Lock()
		s.wpRefresh(&view, forViewer, r.wpConns[e.ID], nil, false)
		r.wpMu.Unlock()
		return true
	})
}

func (src *wpSource) setPos(pos [3]float64) {
	src.pos = pos
	src.blockPos = [3]int32{int32(math.Floor(pos[0])), int32(math.Floor(pos[1])), int32(math.Floor(pos[2]))}
	src.chunk = [2]int32{src.blockPos[0] >> 4, src.blockPos[2] >> 4}
}

func wpCanTransmit(e *Entity) bool {
	return e.Type == EntityTypePlayer || !(e.AttrBase["waypoint_transmit_range"] <= 0 && len(e.AttrMods["waypoint_transmit_range"]) == 0)
}

// wpTransmitters lists potential new connections while the receiver's
// table is locked. The simulation owner reads live bodies.
func (s *Server) wpTransmitters(r *Session) []wpSource {
	dim := r.dimName()
	var out []wpSource
	for _, e := range s.entities.Live() {
		if e.Dim != dim || e.ID == r.entityID.Load() || r.wpConns[e.ID] != nil {
			continue
		}
		// Player sources have a default range. Ordinary mobs only
		// become candidates when their transmit attribute is changed.
		if !wpCanTransmit(e) {
			continue
		}
		src := s.wpSourceOf(e, r)
		if src.transmit > 0 {
			out = append(out, src)
		}
	}
	return out
}

// wpResolve snapshots the connection source keyed by entity id.
func (s *Server) wpResolve(srcID int32, r *Session) wpSource {
	e, ok := s.entities.GetPtr(srcID)
	if !ok {
		return wpSource{id: srcID}
	}
	return s.wpSourceOf(e, r)
}

// wpSourceOf builds the wpSource snapshot for an entity record; live
// player positions come from the session, everything else from the
// record.
func (s *Server) wpSourceOf(e *Entity, receiver *Session) wpSource {
	src := wpSource{
		id:        e.ID,
		uuid:      e.UUID,
		firstTick: e.firstTick,
		alive:     true,
	}
	kn, _ := EntityTypeName(e.Type)
	src.transmit = s.mobAttr(e, kn, "waypoint_transmit_range", 0)
	if ps := e.javaPlayer; ps != nil {
		if ps.wpSourceWithdrawn {
			src.transmit = 0
		}
		x, y, z, _, _, _ := ps.Pos()
		src.pos = [3]float64{x, y, z}
		src.spectator = ps.mode() == GameModeSpectator
		if ps.ver.Protocol == ProtocolVersion && ps.active.Load() {
			// Admission makes a player visible without waiting for a
			// world tick. Mobs still wait through their spawn tick.
			src.firstTick = false
		}
	} else {
		src.pos = [3]float64{e.X, e.Y, e.Z}
	}
	src.setPos(src.pos)
	if receiver != nil && len(e.Passengers) > 0 {
		reID := receiver.entityID.Load()
		// hasIndirectPassenger: the receiver rides somewhere inside the
		// source's passenger tree.
		seen := map[int32]bool{}
		stack := append([]int32{}, e.Passengers...)
		for len(stack) > 0 {
			pid := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if pid == reID {
				src.passenger = true
				break
			}
			if seen[pid] {
				continue
			}
			seen[pid] = true
			if pe, ok := s.entities.GetPtr(pid); ok {
				stack = append(stack, pe.Passengers...)
			}
		}
	}
	return src
}

// wpDistance is Entity.distanceTo — euclidean between positions.
func wpDistance(src wpSource, rx, ry, rz float64) float64 {
	dx := src.pos[0] - rx
	dy := src.pos[1] - ry
	dz := src.pos[2] - rz
	return math.Sqrt(float64(dx*dx) + float64(dy*dy) + float64(dz*dz))
}

func (s *Server) wpChunkVisible(chunk [2]int32, r *Session) bool {
	view := s.wpViewOf(r)
	return view.visible(chunk)
}

// wpRemakeConnections is ServerWaypointManager.remakeConnections:
// the transmitter's identity changed (team join/leave/modify), so every
// receiver re-creates its connection — a live one is replaced by a fresh
// TRACK (no UNTRACK; Table.put drops the old silently), a dead one drops
// with UNTRACK. Fires from the scoreboard's team callbacks.
func (s *Server) wpRemakeConnections(e *Entity) {
	if e.javaPlayer == nil {
		s.wpInvalidateFrame(0)
	} else {
		s.wpInvalidateFrame(e.ID)
	}
	s.sessions.Range(func(_, v any) bool {
		r := v.(*Session)
		if r.state.Load() != StatePlay || r.entityID.Load() == 0 || r.dimName() != e.Dim {
			return true
		}
		r.wpMu.Lock()
		s.wpRemakeFor(r, e)
		r.wpMu.Unlock()
		return true
	})
}

// wpRemakeFor is createConnection on remake: self and locatorBar-off
// receivers skip; the make result replaces any existing conn (TRACK) or
// drops it (UNTRACK).
func (s *Server) wpRemakeFor(r *Session, e *Entity) {
	if e.ID == r.entityID.Load() || !s.wpLocatorBar(r) {
		return
	}
	view := s.wpViewOf(r)
	s.wpRefresh(&view, s.wpSourceOf(e, r), r.wpConns[e.ID], nil, true)
}

// wpRemakeByName remakes one holder's connections — vanilla resolves the
// scoreboard name to an online player only (getPlayerByName), so mob
// members and free-form names never reach here.
func (s *Server) wpRemakeByName(name string) {
	sess := s.findSessionByName(name)
	if sess == nil {
		return
	}
	if e, ok := s.entities.GetPtr(sess.entityID.Load()); ok {
		s.wpRemakeConnections(e)
	}
}

// wpRemakeTeam remakes every member's connections — the scoreboard's
// updateTeamWaypoints for an onTeamChanged (any /team modify).
func (s *Server) wpRemakeTeam(t *team) {
	s.board.mu.Lock()
	members := make([]string, 0, len(t.order))
	members = append(members, t.order...)
	s.board.mu.Unlock()
	for _, n := range members {
		s.wpRemakeByName(n)
	}
}

// wpLocatorBar is isLocatorBarEnabledFor — the receiver's gamerule flag.
func (s *Server) wpLocatorBar(r *Session) bool {
	return s.gameRuleBool("minecraft:locator_bar")
}

// The rule transition owns these notifications. A frozen level may
// never run a waypoint tick between disabling and enabling the bar.
func (s *Server) wpToggleBar(enabled bool) {
	s.sessions.Range(func(_, value any) bool {
		r := value.(*Session)
		if r.state.Load() != StatePlay || !r.active.Load() {
			return true
		}
		if enabled {
			s.waypointUpdatePlayer(r)
		} else {
			s.wpClearReceiver(r)
		}
		return true
	})
}

func (s *Server) wpClearReceiver(r *Session) {
	s.wpInvalidateFrame(0)
	r.wpMu.Lock()
	defer r.wpMu.Unlock()
	for _, c := range r.wpConns {
		s.wpSend(r, wpEncodeOp(1, c))
	}
	clear(r.wpConns)
}

// Attribute commands can change the same range several times in one
// player frame. Only the final value controls the marker change. A zero
// receive range also withdraws the player's own marker until a new
// registration, even if its transmit range is still positive.
func (s *Server) refreshWaypointRanges(p *Session) {
	rx, tx := p.wpReceiveDirty, p.wpTransmitDirty
	p.wpReceiveDirty, p.wpTransmitDirty = false, false
	e, ok := s.entities.GetPtr(p.entityID.Load())
	if !ok {
		return
	}
	if rx {
		if s.mobAttr(e, "player", "waypoint_receive_range", 0) > 0 {
			s.wpVisitPlayer(p, true)
			tx = true
		} else {
			s.wpClearReceiver(p)
			p.wpSourceWithdrawn = true
			s.wpRetireSource(e.ID)
		}
	}
	if tx {
		p.wpSourceWithdrawn = false
		if s.mobAttr(e, "player", "waypoint_transmit_range", 0) > 0 {
			s.wpRemakeConnections(e)
		} else {
			s.wpRetireSource(e.ID)
		}
	}
}

// wpIconFor is locatorBarIcon.cloneAndAssignStyle: the /waypoint-modify
// color wins, else the holder's team color applies — vanilla lifts
// black to 0x303030 so the icon stays readable on the dark bar.
func (s *Server) wpIconFor(e *Entity) (style string, hasColor bool, color int32) {
	icon := e.waypointIcon()
	style = icon.style()
	if icon.HasColor {
		return style, true, icon.Color & 0xffffff
	}
	if t := s.teamOf(s.wpScoreboardName(e)); t != nil && t.color >= 0 {
		if name := chatFormattingID[t.color]; name == "black" {
			return style, true, 0x303030
		} else if rgb, ok := wpNamedColors[name]; ok {
			return style, true, rgb
		}
	}
	return style, false, 0
}

// wpScoreboardName is the entity's team-membership key — the player name
// for player records, the dashed UUID string for everything else, like
// vanilla's getScoreboardName.
func (s *Server) wpScoreboardName(e *Entity) string {
	if e == nil {
		return ""
	}
	if owner := e.javaPlayer; owner != nil && owner.entityID.Load() == e.ID {
		if current, ok := s.sessions.Load(owner.id); ok && current == owner {
			return owner.getName()
		}
	}
	if sess := s.sessionByEntityID(e.ID); sess != nil {
		return sess.getName()
	}
	u := e.UUID
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

// Named waypoint colors use the same RGB values as chat colors.
var wpNamedColors = map[string]int32{
	"black": 0x000000, "dark_blue": 0x0000AA, "dark_green": 0x00AA00,
	"dark_aqua": 0x00AAAA, "dark_red": 0xAA0000, "dark_purple": 0xAA00AA,
	"gold": 0xFFAA00, "gray": 0xAAAAAA, "dark_gray": 0x555555,
	"blue": 0x5555FF, "green": 0x55FF55, "aqua": 0x55FFFF,
	"red": 0xFF5555, "light_purple": 0xFF55FF, "yellow": 0xFFFF55,
	"white": 0xFFFFFF,
}

// wpMakeConnection is LivingEntity.makeWaypointConnectionWith: empty on
// firstTick/self/ignore, else the kind-selected connection.
func (s *Server) wpMakeConnection(view *wpView, src wpSource, marker *wpMarker) *wpConn {
	rx, ry, rz := view.x, view.y, view.z
	if src.transmit <= 0 || src.firstTick || src.id == view.id || src.uuid == view.uuid {
		return nil
	}
	if view.ignores(src) {
		return nil
	}
	conn := &wpConn{uuid: src.uuid}
	if marker != nil {
		conn.style, conn.hasColor, conn.color = marker.style, marker.hasColor, marker.color
	} else {
		e, _ := s.entities.GetPtr(src.id)
		conn.style, conn.hasColor, conn.color = s.wpIconFor(e)
	}
	switch {
	case wpDistance(src, rx, ry, rz) > wpAzimuthDist:
		conn.kind = wpKindAzimuth
		conn.lastAngle = wpAzimuthAngle(src, rx, ry, rz)
	case !view.visible(src.chunk):
		conn.kind = wpKindChunk
		conn.lastChunk = src.chunk
	default:
		conn.kind = wpKindVec3i
		conn.lastPos = src.blockPos
	}
	return conn
}

// wpAzimuthAngle is EntityAzimuthConnection's emitted angle:
// atan2(diff.x, -diff.z) with diff = receiver - source.
func wpAzimuthAngle(src wpSource, rx, _, rz float64) float32 {
	dx := rx - src.pos[0]
	dz := rz - src.pos[2]
	return float32(mthAtan2(dx, -dz))
}

// Refresh one connection while holding the receiver's waypoint lock.
// A forced remake replaces a live marker without an intervening removal.
// Return whether repeating the same visit would leave the link alone.
func (s *Server) wpRefresh(view *wpView, src wpSource, conn *wpConn, marker *wpMarker, force bool) bool {
	_, stable := s.wpRefreshConn(view, src, conn, marker, force)
	return stable
}

func (s *Server) wpRefreshConn(view *wpView, src wpSource, conn *wpConn, marker *wpMarker, force bool) (*wpConn, bool) {
	if src.id == view.id {
		return conn, true
	}
	r := view.session
	if conn != nil && !force && !view.broken(conn, src) {
		return conn, s.wpConnUpdate(conn, src, view)
	}
	next := s.wpMakeConnection(view, src, marker)
	if next == nil {
		if conn != nil {
			s.wpSend(r, wpEncodeOp(1, conn))
			delete(r.wpConns, src.id)
		}
		return nil, true
	}
	if r.wpConns == nil {
		r.wpConns = make(map[int32]*wpConn)
	}
	r.wpConns[src.id] = next
	s.wpSend(r, wpEncodeOp(0, next))
	// A high source can be far away but still in a visible column.
	return next, next.kind != wpKindAzimuth || !view.visible(src.chunk)
}

// broken is the per-kind Connection.isBroken.
func (view *wpView) broken(conn *wpConn, src wpSource) bool {
	rx, ry, rz := view.x, view.y, view.z
	switch conn.kind {
	case wpKindVec3i:
		m := int32(0)
		for i := 0; i < 3; i++ {
			d := src.blockPos[i] - conn.lastPos[i]
			if d < 0 {
				d = -d
			}
			m += d
		}
		return m > 1 || view.ignores(src)
	case wpKindChunk:
		dx := src.chunk[0] - conn.lastChunk[0]
		if dx < 0 {
			dx = -dx
		}
		dz := src.chunk[1] - conn.lastChunk[1]
		if dz < 0 {
			dz = -dz
		}
		chess := dx
		if dz > chess {
			chess = dz
		}
		return chess > 1 || view.ignores(src) || view.visible(conn.lastChunk)
	case wpKindAzimuth:
		return view.ignores(src) ||
			view.visible(src.chunk) ||
			wpDistance(src, rx, ry, rz) <= wpAzimuthDist
	}
	return true
}

// wpConnUpdate is Connection.update: emit UPDATE when the kind's
// contents moved.
func (s *Server) wpConnUpdate(conn *wpConn, src wpSource, view *wpView) bool {
	r := view.session
	switch conn.kind {
	case wpKindVec3i:
		if src.blockPos != conn.lastPos {
			conn.lastPos = src.blockPos
			s.wpSend(r, wpEncodeOp(2, conn))
		}
	case wpKindChunk:
		if src.chunk != conn.lastChunk {
			conn.lastChunk = src.chunk
			s.wpSend(r, wpEncodeOp(2, conn))
			// Moving a chunk marker into view breaks it on the next visit.
			return !view.visible(src.chunk)
		}
	case wpKindAzimuth:
		angle := wpAzimuthAngle(src, view.x, view.y, view.z)
		if d := angle - conn.lastAngle; d > wpAzimuthEpsilon || d < -wpAzimuthEpsilon {
			conn.lastAngle = angle
			s.wpSend(r, wpEncodeOp(2, conn))
		}
	}
	return true
}

// wpSend writes one tracked_waypoint packet to the receiver.
func (s *Server) wpSend(r *Session, body []byte) {
	_ = r.write(r.ids().PlayWaypoint, body)
}

// All operations carry the identifier, icon and location type. The
// removal packet clears the icon even for a colored transmitter.
func wpEncodeOp(op int32, conn *wpConn) []byte {
	if op == 1 {
		out := make([]byte, 0, 21+len(defaultWaypointStyle))
		out = protocol.AppendVarInt(out, op)
		out = append(out, 1) // identifier Either: left = UUID
		out = append(out, conn.uuid[:]...)
		out = protocol.AppendVarInt(out, int32(len(defaultWaypointStyle)))
		out = append(out, defaultWaypointStyle...)
		return append(out, 0, wpKindEmpty)
	}
	extra := 21 // kind (1) + up to 3 VarInts (15) + bool (1) + string len VarInt (up to 4)
	if conn.hasColor {
		extra += 3
	}
	out := make([]byte, 0, 18+len(conn.style)+extra)
	out = protocol.AppendVarInt(out, op)
	out = append(out, 1) // identifier Either: left = UUID
	out = append(out, conn.uuid[:]...)
	out = protocol.AppendVarInt(out, int32(len(conn.style)))
	out = append(out, conn.style...)
	if conn.hasColor {
		// RGB_COLOR is 3 bytes, not an int32.
		out = append(out, 1, byte(conn.color>>16), byte(conn.color>>8), byte(conn.color))
	} else {
		out = append(out, 0)
	}
	out = protocol.AppendVarInt(out, conn.kind)
	switch conn.kind {
	case wpKindVec3i:
		out = protocol.AppendVarInt(out, conn.lastPos[0])
		out = protocol.AppendVarInt(out, conn.lastPos[1])
		out = protocol.AppendVarInt(out, conn.lastPos[2])
	case wpKindChunk:
		out = protocol.AppendVarInt(out, conn.lastChunk[0])
		out = protocol.AppendVarInt(out, conn.lastChunk[1])
	case wpKindAzimuth:
		out = binary.BigEndian.AppendUint32(out, math.Float32bits(conn.lastAngle))
	}
	return out
}

// Player withdrawal clears any waypoint after the tracked body and
// before the global roster entry. This also reaches distant receivers.
func (s *Server) wpRetireSource(id int32) {
	s.wpInvalidateFrame(0)
	s.sessions.Range(func(_, v any) bool {
		r := v.(*Session)
		r.wpMu.Lock()
		if conn := r.wpConns[id]; conn != nil {
			delete(r.wpConns, id)
			s.wpSend(r, wpEncodeOp(1, conn))
		}
		r.wpMu.Unlock()
		return true
	})
}

// wpDropAll forgets a receiver that has left Play.
func (s *Server) wpDropAll(r *Session) {
	s.wpInvalidateFrame(0)
	r.wpMu.Lock()
	r.wpConns = nil
	r.wpMu.Unlock()
}
