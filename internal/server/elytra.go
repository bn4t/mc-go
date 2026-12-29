package server

import (
	"math"
	"math/rand"

	"mc-go/internal/world"
)

// Check every equipment position, including both hands and the two
// command-only slots. The entity filter applies during placement.
func (s *Server) glidingEquipment(sess *Session, effectFrame int64) (usable [playerEquipmentCount]int32, n int) {
	_, _, _, _, _, onGround := sess.Pos()
	if onGround || sess.flying || sess.riding.Load() != 0 {
		return
	}
	if _, ok := playerTravelEffect(sess, effectLevitation, effectFrame); ok {
		return
	}
	sess.invMu.RLock()
	defer sess.invMu.RUnlock()
	for wire, id := range [playerEquipmentCount]int32{
		equipMainHand: itemSlotMainhand, equipOffHand: itemSlotOffhand,
		equipBoots: itemSlotFeet, equipLegs: itemSlotLegs,
		equipChest: itemSlotChest, equipHelmet: itemSlotHead,
		equipBody: itemSlotBody, equipSaddle: itemSlotSaddle,
	} {
		it, _ := sess.commandSlotLocked(id)
		if it != nil && it.canGlideIn(equipSlotNames[wire]) {
			usable[n] = id
			n++
		}
	}
	return
}

func (s *Server) canGlide(sess *Session, effectFrame int64) bool {
	_, n := s.glidingEquipment(sess, effectFrame)
	return n > 0
}

// Glide ingress uses the last sampled water contact. The fluid pass
// measures the inset body against the actual liquid surface. A block
// change alone does not resample it in the middle of a player frame.
func (s *Server) playerInWater(sess *Session) bool {
	if sess.ver.Protocol == ProtocolVersion {
		return sess.inWater
	}
	x, y, z, _, _, _ := sess.Pos()
	feet, _ := world.StateOwner(sess.world().GetBlock(world.Pos{
		X: int(math.Floor(x)), Y: int(math.Floor(y)), Z: int(math.Floor(z)),
	}))
	return feet == "water"
}

// tryStartFallFlying runs the START_FALL_FLYING action:
// tryToStartFallFlying sets shared flag 7 when the player is not
// already gliding, canGlide holds, and they are not in water; any
// other state calls stopFallFlying, which clears the flag (a
// start-fly packet while gliding toggles the glide back off).
func (s *Server) tryStartFallFlying(sess *Session) {
	if sess.fallFlying {
		s.stopFallFlying(sess)
		return
	}
	if !s.canGlide(sess, sess.effectNow()) || s.playerInWater(sess) {
		// Rejected starts dirty the flags even when bit 7 was already
		// clear. They leave ordinary travel velocity alone.
		if sess.ver.Protocol == ProtocolVersion {
			sess.queueSharedFlags()
		}
		return
	}
	x, y, z, _, _, _ := sess.Pos()
	if s.canContinueAirborneMotion(sess, x, y, z) || s.playerFluidTravelAt(sess, x, y, z) {
		sess.glideDelta, _ = s.entities.playerTravelMotion(sess.entityID.Load())
	}
	sess.fallFlying = true
	s.publishGlideFlags(sess)
}

func (s *Server) stopFallFlying(sess *Session) {
	sess.fallFlying = false
	s.resumeFallFlyingTravelMotion(sess)
	s.publishGlideFlags(sess)
}

// Start, stop, Shift and sprint share a single metadata update at the
// next tracking pass. Queries already expose the changed glide state.
func (s *Server) publishGlideFlags(sess *Session) {
	if sess.ver.Protocol == ProtocolVersion {
		sess.queueSharedFlags()
		return
	}
	s.broadcastSharedFlags(sess)
}

// resumeFallFlyingTravelMotion hands the resolved glide velocity to the
// ordinary travel tracker. A query between player frames sees the same
// velocity on either side of the glide flag change.
func (s *Server) resumeFallFlyingTravelMotion(sess *Session) {
	motion := sess.glideDelta
	sess.glideDelta = [3]float64{}
	pose := sess.position()
	if sess.ver.Protocol != ProtocolVersion || pose.OnGround || sess.riding.Load() != 0 ||
		!(s.canContinueAirborneMotion(sess, pose.X, pose.Y, pose.Z) ||
			s.playerFluidTravelAt(sess, pose.X, pose.Y, pose.Z)) {
		return
	}
	id := sess.entityID.Load()
	if s.entities.resumePlayerTravelMotion(id, motion) {
		sess.trackedBodyEntityID = id
		sess.trackedBodyPosition = [3]float64{pose.X, pose.Y, pose.Z}
		sess.supportMotionPending = supportMotionOnDescent
	}
}

// Count completed glide frames. The first point of wear is visible in
// the item query and both packet streams at play_time + 20.
func (s *Server) fallFlyingTick(sess *Session, effectFrame int64) bool {
	if !sess.fallFlying {
		sess.fallFlyTicks = 0
		sess.glideDelta = [3]float64{}
		return false
	}
	usable, n := s.glidingEquipment(sess, effectFrame)
	if n == 0 {
		s.stopFallFlying(sess)
		return false
	}
	sess.fallFlyTicks++
	if sess.fallFlyTicks%20 == 0 {
		id := usable[0]
		if n > 1 {
			id = usable[rand.Intn(n)]
		}
		s.wearStack(sess, 1, func() (*ItemStack, int16) { return sess.commandSlotLocked(id) })
	}
	// LivingEntity.updateFallFlying posts ELYTRA_GLIDE every 10 ticks.
	if sess.fallFlyTicks%10 == 0 {
		x, y, z, _, _, _ := sess.Pos()
		s.emitGameEvent(sess.dimension(), "elytra_glide", x, y, z, sess, "")
	}
	return true
}

type playerGlideFrame struct {
	player         *Session
	effectFrame    int64
	deferredVitals bool
}

// finishPlayerGlideFrames resolves player travel after any rocket entity
// ticks in this frame, under the same simulation action as the player pass.
func (s *Server) finishPlayerGlideFrames(frames []playerGlideFrame) {
	for _, frame := range frames {
		sess := frame.player
		s.travelGlideFrame(sess, frame.effectFrame)
		if !frame.deferredVitals {
			continue
		}
		// Collision damage precedes food regeneration and the play-time
		// score. A lethal collision starts death tracking on the next tick.
		if !sess.dead {
			s.tickHunger(sess, s.gameRuleBool("minecraft:natural_health_regeneration"))
		}
		s.tickPlayerStatsAndHealth(sess, false)
		if !sess.dead {
			s.fallFlyingTick(sess, frame.effectFrame)
			if sess.spawned.Load() {
				s.updatePlayerPose(sess)
			}
		}
		s.flushPlayerEquipmentAndAdvancements(sess)
	}
}

// Gliding uses velocity from any rocket that ticks this frame. Carry
// its food, score, health and equipment updates through the same pass.
func (sess *Session) deferGlideVitals() bool {
	return sess.ver.Protocol == ProtocolVersion && sess.fallFlying && !sess.dead
}

func (s *Server) travelGlideFrame(sess *Session, effectFrame int64) {
	if !sess.fallFlying || sess.dead {
		return
	}
	d := sess.dimension()
	if d == nil || d.w == nil {
		return
	}
	x, y, z, _, _, onGround := sess.Pos()
	switch {
	case sess.inWater || sess.inLava:
		bodyBox := s.playerBodyBox(sess, x, y, z)
		s.playerFluidTravelStep(sess, d, bodyBox, insetPlayerFluidBox(bodyBox), x, y, z, onGround, effectFrame)
	case playerClimbableAt(sess, d.w, x, y, z) != "":
		s.stopFallFlying(sess)
		if body, ok := s.entities.GetPtr(sess.entityID.Load()); ok {
			s.advanceJavaTravelMotionOwned(sess, body, effectFrame)
		}
	default:
		s.glideCollisionTick(sess, effectFrame)
	}
}

// The client owns the player's position between movement reports.
// Each frame sweeps once from that position. Only the resolved velocity
// carries forward. A sufficiently sharp drop in horizontal speed on
// contact causes fly_into_wall damage.
func (s *Server) glideCollisionTick(sess *Session, effectFrame int64) {
	body, ok := s.entities.GetPtr(sess.entityID.Load())
	if !ok {
		return
	}
	sx, sy, sz, yaw, pitch, _ := sess.Pos()
	d := clearSmallPlayerVelocity(sess.glideDelta)
	oldH := math.Sqrt(float64(d[0]*d[0]) + float64(d[2]*d[2]))
	forces := s.playerVerticalForces(sess, body, effectFrame)
	nd := updateFallFlyingDelta(d, yaw, pitch, oldH, forces.effectiveGravity(d[1]))
	cx, cy, cz, hColl := s.sweepGlideBox(sess, sx, sy, sz, nd[0], nd[1], nd[2])
	xColl, zColl := cx != nd[0], cz != nd[2]
	if xColl {
		nd[0] = 0
	}
	if zColl {
		nd[2] = 0
	}
	if cy != nd[1] {
		nd[1] = 0
	}
	sess.glideDelta = nd
	if !hColl {
		return
	}
	newH := math.Sqrt(float64(nd[0]*nd[0]) + float64(nd[2]*nd[2]))
	if f := float32(float64((oldH-newH)*10) - 3); f > 0 {
		snd := int32(soundEventIDs["entity.player.small_fall"])
		if int(f) > 4 {
			snd = int32(soundEventIDs["entity.player.big_fall"])
		}
		s.playSoundSrc(sess.dimName(), sx, sy, sz, snd, srcPlayers, 1, 1, sess)
		s.damageWith(sess, f, translatable("death.attack.flyIntoWall",
			playerChatComponent(sess)), damageSource{typeName: "fly_into_wall"})
	}
}

// updateFallFlyingDelta mirrors LivingEntity.updateFallFlyingMovement:
// gravity is damped by the pitch, diving pulls horizontal speed out
// of the drop, and the horizontal component eases toward the look
// direction's scale — then everything drags by (0.99, 0.98, 0.99).
func updateFallFlyingDelta(d [3]float64, yaw, pitch float32, speed, gravity float64) [3]float64 {
	look, pitchRad := glideLookVector(yaw, pitch)
	lx, lz := look[0], look[2]
	horizLook := math.Sqrt(float64(lx*lx) + float64(lz*lz))
	cosPitch := math.Cos(pitchRad)
	cosSq := cosPitch * cosPitch
	d[1] += float64(gravity * (-1 + float64(0.75*cosSq)))
	if d[1] < 0 && horizLook > 0 {
		a := float64(d[1] * -0.1 * cosSq)
		d[0] += lx * a / horizLook
		d[1] += a
		d[2] += lz * a / horizLook
	}
	if pitchRad < 0 && horizLook > 0 {
		a := speed * float64(-mthSin(pitchRad)) * 0.04
		d[0] += -lx * a / horizLook
		d[1] += float64(a * 3.2)
		d[2] += -lz * a / horizLook
	}
	if horizLook > 0 {
		d[0] += float64((float64(lx/horizLook*speed) - d[0]) * 0.1)
		d[2] += float64((float64(lz/horizLook*speed) - d[2]) * 0.1)
	}
	const horizontalDrag = float64(float32(0.99))
	d[0] *= horizontalDrag
	d[1] *= livingVerticalDrag
	d[2] *= horizontalDrag
	return d
}

// glideLookVector is the quantized look direction used for both glide travel
// and an attached rocket's acceleration.
func glideLookVector(yaw, pitch float32) ([3]float64, float64) {
	const radiansPerDegree = float32(math.Pi / 180)
	yawRad := float64(-yaw * radiansPerDegree)
	pitchRad := float64(pitch * radiansPerDegree)
	pitchCos := mthCos(pitchRad)
	return [3]float64{float64(mthSin(yawRad) * pitchCos), float64(-mthSin(pitchRad)), float64(mthCos(yawRad) * pitchCos)}, pitchRad
}

// sweepGlideBox axis-clamps a gliding player's AABB move the way
// Entity.collideWithShapes does: Y on the raw box, then X on the box
// moved by the resolved Y, then Z on the box moved by resolved X+Y —
// returning the clamped delta and whether either horizontal axis
// collided. The FALL_FLYING pose box is 0.6 wide and 0.6 high.
func (s *Server) sweepGlideBox(sess *Session, x, y, z, dx, dy, dz float64) (cx, cy, cz float64, hColl bool) {
	return s.sweepEntityBox(sess.world(), x, y, z, 0.3, 0.6, dx, dy, dz)
}

// sweepEntityBox resolves a bounding box move in vanilla's
// collideWithShapes order — Y on the raw box, X on the Y-displaced
// box, Z on the (X,Y)-displaced box — returning the clamped
// displacement and whether a horizontal axis bound.
func (s *Server) sweepEntityBox(wd *world.World, x, y, z, half, height, dx, dy, dz float64) (cx, cy, cz float64, hColl bool) {
	cy = s.clampBoxAxis(wd, [2]float64{y, y + height}, dy, 1, x-half, x+half, z-half, z+half)
	cx = s.clampBoxAxis(wd, [2]float64{x - half, x + half}, dx, 0, y+cy, y+height+cy, z-half, z+half)
	cz = s.clampBoxAxis(wd, [2]float64{z - half, z + half}, dz, 2, x-half+cx, x+half+cx, y+cy, y+height+cy)
	return cx, cy, cz, cx != dx || cz != dz
}

// clampBoxAxis returns the maximum displacement the box may move along
// one axis before a solid cell face blocks it — vanilla's
// Shapes.collide on unit cubes. Only boundaries ahead of the box face
// bind: a face already inside a cell's region slides free (existing
// overlap is tolerated) and crossing into a cell stops exactly at its
// entry face. span is the box's extent on the moving axis; o1/o2 are
// its extents on the other two axes (displaced by resolved axes).
// axis: 0=x, 1=y, 2=z.
func (s *Server) clampBoxAxis(wd *world.World, span [2]float64, d float64, axis int, o1min, o1max, o2min, o2max float64) float64 {
	if d == 0 {
		return 0
	}
	face := span[1]
	if d < 0 {
		face = span[0]
	}
	// blocked reports whether the shape in cell c intersects the box's
	// other-axis spans. A horizontal axis sweep sees a cell's shape only
	// where it actually overlaps the box's vertical span — a block
	// standing lower than the box's minY (soul sand at 14/16, honey at
	// 15/16) doesn't bind. For the downward case the scan needs the
	// shape's top rather than a bool, so blockedTop(c) returns the
	// highest collision top over the span cells or 0 when nothing
	// binds.
	shapeTop := func(c int) float64 {
		top := 0.0
		for b1 := int(math.Floor(o1min)); float64(b1) < o1max; b1++ {
			for b2 := int(math.Floor(o2min)); float64(b2) < o2max; b2++ {
				var p world.Pos
				switch axis {
				case 0:
					p = world.Pos{X: c, Y: b1, Z: b2}
				case 1:
					p = world.Pos{X: b1, Y: c, Z: b2}
				default:
					p = world.Pos{X: b1, Y: b2, Z: c}
				}
				if b := wd.GetBlock(p); !world.NonSolid(b) && !moveNoCollision(b) {
					if axis == 1 {
						if t := collisionTopOf(b); t > top {
							top = t
						}
						continue
					}
					// For horizontal sweeps the y row is b1 on axis 0
					// (o1 is the y span) and b2 on axis 2 (o2 is it):
					// skip cells whose shape top stays below the box's
					// minY — resting on top slides free.
					row, ymin := b1, o1min
					if axis == 2 {
						row, ymin = b2, o2min
					}
					if float64(row)+collisionTopOf(b) > ymin {
						return -1
					}
				}
			}
		}
		return top
	}
	blocked := func(c int) bool {
		if axis == 1 {
			return shapeTop(c) > 0
		}
		return shapeTop(c) < 0
	}
	// Vanilla binds a shape only when its entry face is at or ahead of
	// the box face (minX >= box.maxX), so a face already inside a cell
	// slides free — crossing into a cell stops exactly at the entry.
	if d > 0 {
		// Shape planes within native epsilon still bind, including tiny
		// overlap introduced by earlier floating-point movement.
		for b := int(math.Ceil(face - 1e-7)); float64(b) <= face+d; b++ {
			if blocked(b) {
				return math.Min(d, float64(b)-face)
			}
		}
		return d
	}
	if axis == 1 {
		// Downward binds at each cell's collision-shape top rather
		// than its integer ceiling, so partial columns stop the box
		// at their real top face.
		best := d
		for c := int(math.Floor(face + 1e-7)); float64(c)+1.0 > face+d; c-- {
			top := float64(c) + shapeTop(c)
			if shapeTop(c) > 0 && top <= face+1e-7 && top > face+d && top-face > best {
				best = top - face
			}
		}
		return best
	}
	for b := int(math.Floor(face + 1e-7)); float64(b) > face+d; b-- {
		if blocked(b - 1) {
			return math.Max(d, float64(b)-face)
		}
	}
	return d
}
