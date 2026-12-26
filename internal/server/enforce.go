package server

import (
	"math"
	"time"

	"mc-go/api/player"
	"mc-go/internal/event"
	"mc-go/internal/plugin"
	"mc-go/internal/world"
)

// PlayerTeleport is published on TopicPlayerTeleport for plugins (e.g.
// anticheat) whenever the server initiates a teleport. Client-driven
// movement never emits this; plugins use it to excuse the next
// movement spike instead of flagging it.
type PlayerTeleport = event.PlayerTeleport

func (s *Server) disconnectPlayOwned(sess *Session, reason component, retirementReason string) {
	s.disconnectPlaySessionsOwned([]*Session{sess}, reason, retirementReason)
}

func (s *Server) disconnectPlaySessionsOwned(sessions []*Session, reason component, retirementReason string) {
	// Make each disconnect terminal before retiring any of the players.
	// Retirement broadcasts departures to the remaining Play sessions.
	for _, sess := range sessions {
		sess.disconnectPlayAfterWrite(reason)
	}
	for _, sess := range sessions {
		admitted := sess.playerRecord.admitted
		if admitted && sess.disconnectSnapshot == nil && sess.reconfiguration.Load() == nil {
			s.releaseDisconnectWorldLinksOwned(sess)
		}
		s.retirePlayerOwned(&sess.playerRecord, retirementReason)
		if admitted && sess.disconnectSnapshot == nil {
			snapshot := s.snapshotDisconnectedPlayerOwned(sess, sess.getName())
			sess.disconnectSnapshot = &snapshot
		}
	}
}

// KickPlayer disconnects a live player with a plain-text reason.
// It reports whether an admitted player was retired.
func (s *Server) KickPlayer(name, reason string) bool {
	var applied bool
	s.simulationAction(func() { applied = s.kickPlayerOwned(name, reason) })
	return applied
}

func (s *Server) kickPlayerOwned(name, reason string) bool {
	if s.ShuttingDown() {
		return false
	}
	p := s.findPlayerByNameOwned(name)
	if p == nil {
		return false
	}
	return s.kickPlayerRecordOwned(p, reason)
}

func (s *Server) kickPlayerRecordOwned(p *playerRecord, reason string) bool {
	if s.ShuttingDown() || p == nil || !p.active.Load() {
		return false
	}
	if sess := p.java; sess != nil {
		s.SendPlayDisconnect(sess, reason)
		// Retire identity now; only the real Java transport needs a flush grace.
		go func() {
			time.Sleep(200 * time.Millisecond)
			_ = sess.conn.Close()
		}()
	}
	s.retirePlayerOwned(p, reason)
	return true
}

// TeleportPlayer server-teleports a live player, issuing a fresh
// teleport id the client confirms. It reports whether the player was
// online.
func (s *Server) TeleportPlayer(name string, x, y, z float64) bool {
	var applied bool
	s.simulationAction(func() { applied = s.teleportPlayerOwned(name, x, y, z) })
	return applied
}

func (s *Server) teleportPlayerOwned(name string, x, y, z float64) bool {
	p := s.findPlayerByNameOwned(name)
	if p == nil {
		return false
	}
	pose := p.position()
	pose.X, pose.Y, pose.Z = x, y, z
	return s.teleportPlayerRecordOwned(p, pose)
}

// TeleportPlayerRot is TeleportPlayer with the look direction set too,
// the /tp <x> <y> <z> <yaw> <pitch> form vanilla supports.
func (s *Server) TeleportPlayerRot(name string, x, y, z float64, yaw, pitch float32) bool {
	var applied bool
	s.simulationAction(func() { applied = s.teleportPlayerRot(name, x, y, z, yaw, pitch) })
	return applied
}

func (s *Server) teleportPlayerRot(name string, x, y, z float64, yaw, pitch float32) bool {
	if s.ShuttingDown() || badFloat(x) || badFloat(y) || badFloat(z) || badFloat(float64(yaw)) || badFloat(float64(pitch)) {
		return false
	}
	p := s.findPlayerByNameOwned(name)
	if p == nil {
		return false
	}
	pose := p.position()
	pose.X, pose.Y, pose.Z, pose.Yaw, pose.Pitch = x, y, z, yaw, pitch
	return s.teleportPlayerRecordOwned(p, pose)
}

func (s *Server) teleportPlayerRecordOwned(p *playerRecord, pose player.Pose) bool {
	return s.teleportPlayerRecordWithSyncOwned(p, pose, pose, 0, false)
}

func (s *Server) teleportPlayerRecordWithSyncOwned(p *playerRecord, pose, syncPose player.Pose, flags int32, trackCommand bool) bool {
	if s.ShuttingDown() || p == nil || !p.active.Load() || badFloat(pose.X) || badFloat(pose.Y) || badFloat(pose.Z) || badFloat(float64(pose.Yaw)) || badFloat(float64(pose.Pitch)) {
		return false
	}
	previous := p.position()
	if trackCommand && p.java != nil && s.entities.trackCommandTeleport(p.java, pose) {
		p.setPosition(pose)
		p.java.supportMotionPending = supportMotionNone
		s.publishPlayerMovedOwned(p)
	} else {
		s.commitPlayerPoseOwned(p, pose)
	}
	if p.java != nil && (pose.X != previous.X || pose.Y != previous.Y || pose.Z != previous.Z) {
		s.waypointPlayerMoved(p.java)
	}
	if flags != 0 && p.java != nil && p.java.ver.Protocol == ProtocolVersion {
		_ = s.sendSyncPosFlags(p.java, syncPose.X, syncPose.Y, syncPose.Z, syncPose.Yaw, syncPose.Pitch, flags)
	} else {
		s.correctPlayerOwned(p, pose)
	}
	// Stream the destination like a move does, so a far teleport does
	// not leave the client floating over unloaded columns until its
	// next movement packet arrives.
	if sess := p.java; sess != nil {
		s.flushTeleportDestinationChanges(sess, pose)
		if sess.ver.Protocol == ProtocolVersion && s.clock.isFrozen() && sectOf(previous.X, previous.Y, previous.Z) != sectOf(pose.X, pose.Y, pose.Z) {
			s.deferTeleportPairing(sess, previous.X, previous.Z)
		}
		cx, cz := chunkCenterAt(pose.X, pose.Z)
		windowErr := s.sendWindow(sess, cx, cz)
		s.sendCenterChunk(sess, cx, cz)
		if windowErr == nil {
			sess.scheduleTeleportTravelMotion(pose.X, pose.Y, pose.Z)
		}
	}
	if s.bus != nil {
		s.bus.Publish(event.TopicPlayerTeleport, PlayerTeleport{ID: p.ID(), Name: p.profile().Name, X: pose.X, Y: pose.Y, Z: pose.Z})
	}
	return true
}

// The stock client can move out of an old solid cell between a position sync
// and a delayed chunk-holder broadcast. Publish the pending destination batch
// directly after the sync when it covers the player's arrival box or support.
func (s *Server) flushTeleportDestinationChanges(sess *Session, pose player.Pose) {
	if !s.ticking.Load() || sess.ver.Protocol != ProtocolVersion || sess.gone() ||
		math.Abs(pose.X) > 30_000_000 || math.Abs(pose.Z) > 30_000_000 {
		return
	}
	d := sess.dimension()
	half, height := s.playerCollisionDims(&sess.playerRecord)
	const epsilon = 1e-7
	minY := max(d.minY, floor(pose.Y-epsilon))
	maxY := min(d.minY+d.height-1, floor(pose.Y+height-epsilon))
	var columns map[[2]int]bool
	s.dirtyMu.Lock()
	for x := floor(pose.X - half + epsilon); x <= floor(pose.X+half-epsilon); x++ {
		for z := floor(pose.Z - half + epsilon); z <= floor(pose.Z+half-epsilon); z++ {
			for y := minY; y <= maxY; y++ {
				section, local := blockChangeSlot(d, world.Pos{X: x, Y: y, Z: z})
				if s.dirtyBlocks[section].has(local) {
					if columns == nil {
						columns = make(map[[2]int]bool)
					}
					columns[[2]int{section.x, section.z}] = true
					break
				}
			}
		}
	}
	s.dirtyMu.Unlock()
	for column := range columns {
		if !sess.chunkSeen(column[0], column[1]) {
			delete(columns, column)
		}
	}
	if len(columns) != 0 {
		s.emitLightUpdateFor(d, columns)
		s.flushBlockChanges(d, columns)
	}
}

// PlayerStateOf snapshots a live player's observable state for
// plugins: position, look, grounded flag, last measured round-trip,
// and gamemode. The second result reports whether the player is online.
func (s *Server) PlayerStateOf(name string) (plugin.PlayerState, bool) {
	id, found := s.playerIDByName(name)
	if !found {
		return plugin.PlayerState{}, false
	}
	return s.pluginPlayerStateID(id)
}

func (s *Server) pluginPlayerStateID(id player.ID) (plugin.PlayerState, bool) {
	state, found := s.playerStateByID(id)
	if !found {
		return plugin.PlayerState{}, false
	}
	result := plugin.PlayerState{ID: state.ID, Name: state.Profile.Name, X: state.Pose.X, Y: state.Pose.Y, Z: state.Pose.Z, Yaw: state.Pose.Yaw, Pitch: state.Pose.Pitch, OnGround: state.Pose.OnGround, Gamemode: state.Gamemode}
	// Keep-alive latency is independent transport telemetry, not pose state.
	if p := s.findPlayerByIDOwned(id); p != nil && p.java != nil {
		result.Latency = p.java.latency()
	}
	return result, true
}

// ReportViolation publishes a plugin-raised anticheat violation for
// other plugins (loggers, punishers, dashboards) to consume.
func (s *Server) ReportViolation(v plugin.Violation) {
	if s.bus != nil {
		s.bus.Publish(event.TopicViolation, v)
	}
}
