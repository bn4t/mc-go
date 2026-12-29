package server

import (
	"mc-go/internal/protocol"
)

// playerPoseDims is Avatar.POSES's box for the synced pose: half the
// width and the full height at the feet. The scalable dims all share
// the 0.6 half-width 0.3; SLEEPING/DYING shrink to the 0.2×0.2 fixed
// box, and every unmapped pose (LONG_JUMPING, SITTING, ...) takes the
// STANDING entry in vanilla's getOrDefault. EntityDimensions stores
// float dimensions; widen those values only after its float half-width.
func playerPoseDims(pose int32) (halfW, height float64) {
	return playerPoseDimsAtScale(pose, 1)
}

// LivingEntity.getDimensions applies the effective scale through
// EntityDimensions.scale. Float width/height multiply before the float
// half-width calculation; sleeping and dying dimensions are fixed.
func playerPoseDimsAtScale(pose int32, scale float32) (halfW, height float64) {
	width, h := float32(.6), float32(1.8)
	switch pose {
	case 2, 7:
		width, h, scale = .2, .2, 1
	case 5:
		h = 1.5
	case 1, 3, 4:
		h = .6
	}
	width *= scale
	h *= scale
	return float64(width / 2), float64(h)
}

// Use the synchronized pose and cached effective scale for both
// command origins and explosion knockback directions.
func (s *Server) playerEyeHeight(player *Session) float64 {
	pose := int32(0)
	if e, ok := s.entities.Get(player.entityID.Load()); ok {
		pose = e.Pose
	}
	return player.eyeHeightAtPose(pose)
}

func (sess *Session) eyeHeightAtPose(pose int32) float64 {
	scale := sess.collisionScale
	if scale == 0 || pose == 2 || pose == 7 {
		scale = 1
	}
	return float64(float32(playerPoseEyeHeight(pose)) * scale)
}

// playerDesiredPose is Player.getDesiredPose: the pose the input state
// asks for before the fit check negotiates it down. SPIN_ATTACK is
// unreachable (riptide isn't modelled).
func playerDesiredPose(sess *Session) int32 {
	switch {
	case sess.sleeping.Load():
		return 2 // SLEEPING
	case sess.swimming:
		return 3 // SWIMMING
	case sess.fallFlying:
		return 1 // FALL_FLYING
	case sess.sneaking && !sess.flying:
		return 5 // CROUCHING
	default:
		return 0 // STANDING
	}
}

// playerCanFit is canPlayerFitWithinBlocksAndEntitiesWhen: the pose's
// bounding box at the feet must clear every block collision shape and
// every entity vanilla's noCollision counts — the hard-collidable set
// (boats, shulkers, happy ghasts), excluding the player itself and
// anything sharing its vehicle (canCollideWith folds pairs out).
func (s *Server) playerCanFit(sess *Session, pose int32) bool {
	x, y, z, _, _, _ := sess.Pos()
	d := sess.dimension()
	eid := sess.entityID.Load()
	riding := sess.riding.Load()
	scale := s.playerEffectiveScale(&sess.playerRecord)
	return s.playerCanFitAt(sess, d, x, y, z, eid, riding, scale, pose)
}

func (s *Server) playerCanFitAt(sess *Session, d *dimension, x, y, z float64, eid, riding int32, scale float32, pose int32) bool {
	half, h := playerPoseDimsAtScale(pose, scale)
	// Player.canPlayerFitWithinBlocksAndEntitiesWhen deflates the pose
	// box by 1e-7. Test the full shape, including its lower and lateral
	// bounds: a top slab above the head is not a solid cell-height column.
	const epsilon = 1e-7
	box := aabb{x - half + epsilon, y + epsilon, z - half + epsilon, x + half - epsilon, y + h - epsilon, z + half - epsilon}
	if !sess.terrain.clear(d.w, box) && playerPoseBlockCollision(sess, box) {
		return false
	}
	return !s.entities.hardEntityBlocksBox(d.name, eid, riding, box)
}

// updatePlayerPose is Player.updatePlayerPose: an every-player-tick
// pass that only runs while the smallest pose box still fits, resolves
// getDesiredPose through the fit ladder (spectator and passengers keep
// their desired pose outright, otherwise CROUCHING beats SWIMMING),
// and writes DATA_POSE on change — the change rides the entity-data
// diff to the owning client and every tracker.
func (s *Server) updatePlayerPose(sess *Session) {
	x, y, z, _, _, _ := sess.Pos()
	d := sess.dimension()
	eid := sess.entityID.Load()
	riding := sess.riding.Load()
	desired := playerDesiredPose(sess)
	m := s.entities
	m.mu.RLock()
	entity := m.byID[eid]
	scale := effectiveScaleOf(entity)
	curPose := int32(-1)
	if entity != nil {
		curPose = entity.Pose
	}
	m.mu.RUnlock()

	// Standing (0) and crouching (5) boxes strictly contain swimming (3)
	// at every positive scale. When terrain.clear proves no static or
	// context-dependent block intersects the larger box and no hard entity
	// intersects it, both pose 3 and desired are guaranteed to fit.
	if desired == 0 || desired == 5 {
		half, h := playerPoseDimsAtScale(desired, scale)
		const epsilon = 1e-7
		box := aabb{x - half + epsilon, y + epsilon, z - half + epsilon, x + half - epsilon, y + h - epsilon, z + half - epsilon}
		if sess.terrain.clear(d.w, box) && !m.hardEntityBlocksBox(d.name, eid, riding, box) {
			if entity != nil && curPose != desired {
				s.setPlayerPose(sess, desired)
			}
			return
		}
	}

	if !s.playerCanFitAt(sess, d, x, y, z, eid, riding, scale, 3) {
		return
	}
	var actual int32
	if sess.mode() == GameModeSpectator || riding != 0 || desired == 3 || desired == 1 || s.playerCanFitAt(sess, d, x, y, z, eid, riding, scale, desired) {
		actual = desired
	} else if desired != 5 && s.playerCanFitAt(sess, d, x, y, z, eid, riding, scale, 5) {
		actual = 5
	} else {
		actual = 3
	}
	if entity != nil && curPose == actual {
		return
	}
	s.setPlayerPose(sess, actual)
}

func (s *Server) setPlayerPose(sess *Session, actual int32) {
	eid := sess.entityID.Load()
	e, ok := s.entities.GetPtr(eid)
	if !ok || e.Pose == actual {
		return
	}
	e.Pose = actual
	s.refreshPlayerCollisionScale(&sess.playerRecord)
	// setSynchedData marks the entry dirty; the Set Entity Data packet
	// rides the next tracker pass (sendChanges), which runs after the
	// commands drained this tick — so a teleport's reply always lands
	// on the wire before the pose emit. Emitting inline here would race
	// that reply: commands run on the read goroutine while this pass
	// is the game thread.
	sess.poseEmit.Store(actual + 1)
}

// poseFlush sends pending player metadata to the owner and viewers.
// The replacement body's pairing snapshot does not consume its first
// health update. A key press does not force a pose change.
func (s *Server) poseFlush(sess *Session) {
	actual := sess.poseEmit.Swap(0) - 1
	// The private Set Health is coalesced at the end of a player
	// frame. Publish health and any arrows from that hit together
	// on the first tracker pass after the private update.
	wait := sess.healthDirty.Load() && !sess.respawnHealthDirty && sess.trackedHealth != sess.health
	health := sess.respawnHealthDirty || sess.hasTrackedHealth && sess.trackedHealth != sess.health && !wait
	arrows := sess.embedded.count != sess.trackedArrows && !wait
	effects := !wait && sess.effectDisplay.changed(sess.trackedEffects)
	flags := sess.sharedFlagsDirty && !wait
	if actual < 0 && !flags && !health && !arrows && !effects && sess.pendingBed == nil {
		return
	}
	eid := sess.entityID.Load()
	var b protocol.Buffer
	b.VarInt(eid)
	if flags {
		sess.sharedFlagsDirty = false
		b.Byte(0) // shared flags
		b.Byte(0) // byte
		b.Byte(byte(sess.sharedFlags.Load()))
	}
	if actual >= 0 {
		b.Byte(metaPoseIndex)
		b.Byte(metaPoseType)
		b.VarInt(actual)
	}
	if health {
		sess.respawnHealthDirty = false
		sess.hasTrackedHealth = true
		sess.trackedHealth = sess.health
		b.Byte(9)   // health
		b.VarInt(3) // float
		b.Float(sess.health)
	}
	if effects {
		sess.effectDisplay.writeChange(&b, sess.trackedEffects)
		sess.effectDisplay.refresh = false
		sess.trackedEffects = sess.effectDisplay
	}
	if arrows {
		sess.embedded.writeChange(&b, sess.trackedArrows)
		sess.trackedArrows = sess.embedded.count
	}
	if u := sess.pendingBed; u != nil {
		u.writePosition(&b)
		sess.pendingBed = nil
	}
	b.Byte(0xFF)
	body := b.Bytes()
	cache := javaEntityBodyCache{}
	s.sessions.Range(func(_, v any) bool {
		os := v.(*Session)
		if os.state.Load() != StatePlay || !os.spawned.Load() {
			return true
		}
		if os != sess && !os.tracksEntity(eid) {
			return true
		}
		_ = cache.writeMetadata(os, mustEntityType("player"), body)
		return true
	})
}
