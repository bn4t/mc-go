package server

import "mc-go/internal/protocol"

func (e *Entity) playerBodyTracker() *Session {
	owner := e.javaPlayer
	if owner != nil && owner.trackedBodyEntityID == e.ID && e.syncInit && owner.riding.Load() == 0 {
		return owner
	}
	return nil
}

// playerHeadTrackingTick advances the real player's tracker independently of
// world simulation. Vanilla's ChunkMap.tick walks the whole entityMap —
// ServerPlayer included — so a player's TrackedEntity rides the same
// ServerEntity.sendChanges as every other tracked entity: a stationary
// player observed by another client answers its pairing with a tick-0
// zero-delta move_entity_pos, then forced tickCount%60 zero-delta
// periodics every 60 ticks, and one entity_position_sync once
// teleportDelay passes 400 gate-opens (401 × interval 2 = 802 ticks
// after the last absolute). Ordinary 776 movement uses this pass once
// an absolute has established the observer base.
// Immediate position updates re-latch the base in the movement path.
//
// Riders keep the head-only half: mc-go seats a riding player through
// rideTickStep's session weld and the rider's movement echoes, never a
// per-tick record weld, so a tracker position packet from a rider whose
// client stops sending would carry a stale seat. Vanilla's rider
// cadence rides positionRider's per-tick record weld — a recorded
// open gap.
func (s *Server) playerHeadTrackingTick(sess *Session) {
	s.playerHeadTrackingAt(sess, sess.effectNow())
}

func (s *Server) playerHeadTrackingAt(sess *Session, effectFrame int64) {
	e, ok := s.entities.GetPtr(sess.entityID.Load())
	if !ok || e.presenceOnly {
		return
	}
	// The first regular player interval after the initial base update
	// restores Creative reach on the owner and all current viewers.
	if sess.respawnReachPending && e.SyncCount >= s.entitySyncInterval(e) {
		sess.respawnReachPending = false
		if sess.mode() == GameModeCreative {
			s.flushTrackedPlayerBatch()
			s.broadcastAttributeBody(e, updateRangeAttributes(e.ID, GameModeCreative, e.AttrBase))
		}
	}
	// In a frozen world a command can move the viewer to another
	// section with no movement packet. This can also happen after
	// the first client movement has ended deferred chunk pairing.
	if (sess.ver.Protocol == ProtocolVersion || sess.deferChunkPairing) && s.clock.isFrozen() {
		x, y, z, _, _, _ := sess.Pos()
		if section := sectOf(x, y, z); section != sess.lastTrackSect {
			s.flushTrackedPlayerBatch()
			if sess.ver.Protocol == ProtocolVersion {
				e.lastSect = section
			}
			s.refreshPlayerPairs(sess, e)
			sess.lastTrackSect = section
		}
	}
	sess.beforeTeleportColumns = nil
	if sess.riding.Load() != 0 {
		sess.supportMotionPending = supportMotionNone
		if !e.syncInit {
			s.latchSyncBaseline(e)
		}
		if e.SyncCount%s.entitySyncInterval(e) == 0 || e.PosDirty || e.MetaDirty || e.NeedsSync {
			head := angleByte(e.HeadYaw)
			if head != e.lastYHeadB {
				e.lastYHeadB = head
				var body protocol.Buffer
				body.VarInt(e.ID)
				body.Byte(head)
				if s.simulation.playerTrack.active {
					s.queueTrackedPlayerUpdate(e.ID, e.Dim, trackedPlayerUpdate{head: body.Bytes()})
				} else {
					s.broadcastToTrackers(e, body.Bytes(), func(ids idSet) int32 { return ids.PlayRotateHead })
				}
			}
		}
		e.SyncCount++
		return
	}
	if sess.respawnHealthDirty && e.playerBodyTracker() == nil {
		// The replacement starts at zero velocity. Its first tracker
		// update still precedes gravity, even before Player Loaded.
		s.startPlayerTravelMotionOwned(sess, e, true)
	}
	if e.playerBodyTracker() != nil && s.playerFluidTravelContact(sess) {
		s.mobSyncFlush(e)
		return
	}
	if sess.supportMotionPending == supportMotionAfterTeleport {
		s.startTeleportTravelMotionWhenReadyOwned(sess, e)
	}
	_, levitating := playerTravelEffect(sess, effectLevitation, effectFrame)
	if levitating && sess.spawned.Load() && e.playerBodyTracker() == nil {
		s.startPlayerTravelMotionOwned(sess, e, true)
	}
	trackedBody := e.playerBodyTracker() != nil
	// A settled player retains the downward gravity value at rest.
	moving := e.MotionX != 0 || e.MotionY > 0 || e.MotionZ != 0
	if trackedBody && e.Grounded && !moving && e.MotionY < 0 && sess.supportMotionPending == supportMotionNone {
		// A world edit can take away the footing of a player who sends no movement.
		d := sess.dimension()
		x, y, z, _, _, _ := sess.Pos()
		if _, tracked := s.entities.playerTravelMotion(e.ID); tracked && d != nil && d.w != nil &&
			!s.playerHasFootSupportAt(sess, x, y, z) && s.canContinueAirborneMotion(sess, x, y, z) {
			sess.supportMotionPending = supportMotionOnDescent
		}
	}
	takeoff := sess.supportMotionPending == supportMotionOnTakeoff
	if trackedBody && (takeoff || sess.supportMotionPending == supportMotionOnDescent) {
		// A jump forces this pass even between intervals. Publish the
		// initial impulse before gravity changes it.
		if takeoff {
			e.NeedsSync = true
		}
		s.mobSyncFlush(e)
		if takeoff {
			sess.supportMotionPending = supportMotionNone
			if e.Grounded {
				// A same-frame ground report leaves another contact
				// transition to publish. As for a rebound, sample travel
				// before physics until the next support collision.
				sess.supportMotionPending = supportMotionOnDescent
			}
		}
		s.flushTrackedPlayerBatch()
		s.advanceJavaTravelMotionOwned(sess, e, effectFrame)
		return
	}
	// Travelling players already read the new drag on their next frame.
	if e.Grounded && trackedBody && (e.AttrsDirty["gravity"] || !moving && e.AttrsDirty["air_drag_modifier"]) {
		sess.supportMotionPending = supportMotionNextFrame
	}
	if (!e.Grounded || sess.supportMotionPending != supportMotionNone || levitating || moving) && trackedBody {
		s.flushTrackedPlayerBatch()
		s.advanceJavaTravelMotionOwned(sess, e, effectFrame)
	} else {
		s.resetStationaryPlayerPowderFall(sess)
	}
	s.mobSyncFlush(e)
}
