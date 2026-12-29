package server

import (
	"context"
	"errors"
	"log"
	"math"
	"time"

	"mc-go/api/frontend"
	"mc-go/api/plugin"
	"mc-go/internal/event"
	"mc-go/internal/world"
)

type playerMovementDecision struct {
	move    frontend.Movement
	allowed bool
	correct bool
}

// validatePlayerMovementOwned is the shared avatar movement rule. Hooks observe
// the same proposal and all frontends revalidate their result before any pose,
// entity record or observer is changed. Passenger handling is Java-only today.
func (s *Server) validatePlayerMovementOwned(ctx context.Context, p *playerRecord, from, move frontend.Movement, w *world.World, passenger bool) playerMovementDecision {
	decision, _, _, _, _ := s.validatePlayerMovementWithContextOwned(ctx, p, from, move, passenger)
	return decision
}

func (s *Server) validatePlayerMovementWithContextOwned(ctx context.Context, p *playerRecord, from, move frontend.Movement, passenger bool) (playerMovementDecision, *dimension, *Entity, float64, float64) {
	modified := false
	if s.hooks.HasMoveHooks() || ctx.Err() != nil {
		proposal := plugin.Move{
			ID: p.ID(), Player: p.profile().Name,
			From: plugin.Position{X: from.X, Y: from.Y, Z: from.Z, Yaw: from.Yaw, Pitch: from.Pitch, OnGround: from.OnGround},
			To:   plugin.Position{X: move.X, Y: move.Y, Z: move.Z, Yaw: move.Yaw, Pitch: move.Pitch, OnGround: move.OnGround},
		}
		original := proposal.To
		proposal, allowed, hookErr := s.hooks.BeforeMoveE(ctx, proposal)
		var callbackErr *plugin.CallbackError
		if errors.As(hookErr, &callbackErr) {
			log.Printf("plugin movement hook: %v", callbackErr)
		}
		if !allowed {
			return playerMovementDecision{move: from, correct: true}, nil, nil, 0, 0
		}
		target := proposal.To
		modified = target != original
		move = frontend.Movement{X: target.X, Y: target.Y, Z: target.Z, Yaw: target.Yaw, Pitch: target.Pitch, OnGround: target.OnGround}
	}
	if badFloat(move.X) || badFloat(move.Y) || badFloat(move.Z) || badFloat(float64(move.Yaw)) || badFloat(float64(move.Pitch)) {
		return playerMovementDecision{move: from, correct: modified}, nil, nil, 0, 0
	}
	const border = 29999984.0
	if move.X < -border || move.X > border || move.Z < -border || move.Z > border || move.Y < -2048 || move.Y > 2048 {
		return playerMovementDecision{move: from, correct: modified}, nil, nil, 0, 0
	}
	if passenger {
		move.X, move.Y, move.Z = from.X, from.Y, from.Z
		return playerMovementDecision{move: move, allowed: true}, nil, nil, 0, 0
	}
	d := p.dimension()
	entity, half, height := s.playerEntityAndDims(p)
	if p.mode() != GameModeSpectator && (move.X != from.X || move.Y != from.Y || move.Z != from.Z) {
		clear := p.java != nil && d != nil && p.java.terrain.clear(d.w, movementContactBox(move.X, move.Y, move.Z, half, height))
		if !clear && s.playerBoxCollidesInDimension(d, from.X, from.Y, from.Z, move.X, move.Y, move.Z, half, height) {
			return playerMovementDecision{move: from, correct: true}, d, entity, half, height
		}
	}
	return playerMovementDecision{move: move, allowed: true, correct: modified}, d, entity, half, height
}

// applyPlayerRecordMoveOwned is shared by real Java players and neutral avatars.
// The record owns identity and pose; its optional Java adapter supplies only the
// additional, already-existing Java gameplay/replication behavior.
func (s *Server) applyPlayerRecordMoveOwned(p *playerRecord, move frontend.Movement) bool {
	return s.applyPlayerRecordMoveContextOwned(s.runtimeCtx, p, move)
}

func (s *Server) applyPlayerRecordMoveContextOwned(ctx context.Context, p *playerRecord, move frontend.Movement) bool {
	if actionContextError(ctx) != nil || s.ShuttingDown() || !p.active.Load() || (p.avatar != nil && p.avatar.closed.Load()) {
		return false
	}
	from, at := p.position(), time.Now()
	passenger := p.java != nil && p.java.riding.Load() != 0
	if passenger || s.hooks.HasMoveHooks() {
		s.completeMovementRunOwned()
	}
	decision, d, entity, half, height := s.validatePlayerMovementWithContextOwned(ctx, p, from, move, passenger)
	// A synchronous hook may block while its request or attachment is canceled,
	// or close its own connection. Neither a pose nor a correction may be
	// published after that terminal condition becomes observable.
	if actionContextError(ctx) != nil || s.ShuttingDown() || !p.active.Load() || (p.avatar != nil && p.avatar.closed.Load()) {
		return false
	}
	if !decision.allowed {
		if decision.correct {
			s.completeMovementRunOwned()
			s.correctPlayerOwned(p, from)
		}
		return false
	}
	move = decision.move
	if passenger {
		s.commitPlayerPoseOwned(p, move)
		// A passenger keeps its seat but an accepted movement still
		// refreshes tracking, including after a mounted dimension change.
		if p.java.ver.Protocol == ProtocolVersion {
			s.refreshMovementTracking(p.java)
		}
		return true
	}
	trackJavaMovement := p.java != nil && p.java.ver.Protocol == ProtocolVersion && !decision.correct
	var takeoff playerTakeoff
	var trackBody, settleSupport, retainTeleportTravel bool
	if trackJavaMovement {
		if from.OnGround && !move.OnGround && move.Y > from.Y {
			takeoff = s.supportedPlayerTakeoffOwned(p.java, from, move)
		}
		trackBody, settleSupport = s.trackJavaPlayerMotionOwned(p.java, from, move, takeoff)
		retainTeleportTravel = !settleSupport && takeoff.impulse[1] == 0 && p.java.pendingTeleportAt(move)
	}
	s.commitPlayerMoveEffectsOwned(p, from, move, at, trackBody, settleSupport, decision.correct, takeoff, d, entity, half, height)
	if retainTeleportTravel {
		p.java.supportMotionPending = supportMotionAfterTeleport
	}
	if s.bus != nil && s.bus.HasSubscribers() {
		latency := time.Duration(0)
		if p.java != nil {
			latency = p.java.latency()
		}
		s.bus.Publish(event.TopicPlayerMove, PlayerMove{
			ID: p.ID(), Name: p.profile().Name, X: move.X, Y: move.Y, Z: move.Z,
			FromX: from.X, FromY: from.Y, FromZ: from.Z,
			Yaw: move.Yaw, Pitch: move.Pitch, OnGround: move.OnGround,
			At: at, Latency: latency,
		})
	}
	if p.java != nil {
		s.syncPlayerChunkWindowAfterMoveOwned(p.java, p.java.dimension(), move.X, move.Z)
	}
	return true
}

type playerSupportMotion uint8

const (
	supportMotionNone playerSupportMotion = iota
	supportMotionNextFrame
	supportMotionOnDescent
	supportMotionOnTakeoff
	supportMotionAfterTeleport
)

type playerTeleportTravel struct {
	position [3]float64
	syncNext int32
}

func (sess *Session) pendingTeleportAt(move frontend.Movement) bool {
	return sess.supportMotionPending == supportMotionAfterTeleport &&
		sess.teleportTravelPending.syncNext == sess.teleportNext.Load() &&
		sess.teleportTravelPending.position == [3]float64{move.X, move.Y, move.Z}
}

// The initial zero-velocity travel step leaves a command's ground flag
// intact, even over air. Both jump eligibility and its statistics use
// that flag until a downward step resolves contact.
func (sess *Session) travelGrounded(from frontend.Movement) bool {
	if !from.OnGround || (sess.supportMotionPending != supportMotionOnDescent && !sess.pendingTeleportAt(from)) {
		return false
	}
	id := sess.entityID.Load()
	return id != 0 && sess.trackedBodyEntityID == id
}

// A rise that doesn't start a jump keeps the current vertical motion.
// A landing at a lower position still follows the support path.
func keepsPlayerDescent(from, move frontend.Movement) bool {
	return !move.OnGround || move.Y >= from.Y
}

// Grounded movement already has a tracker baseline. Reserve support queries
// for entry and ground-state changes, rather than steady movement packets.
func (s *Server) trackJavaPlayerMotionOwned(sess *Session, from, move frontend.Movement, takeoff playerTakeoff) (trackBody, settleSupport bool) {
	if takeoff.impulse[1] > 0 {
		return true, false
	}
	eid := sess.entityID.Load()
	tracked := eid != 0 && sess.trackedBodyEntityID == eid
	// Only an accepted client move from the current command destination
	// can move the pending gravity step. A separate displacement (such
	// as a piston push) must still invalidate the original position.
	if tracked && sess.pendingTeleportAt(from) && keepsPlayerDescent(from, move) {
		if sess.pendingTeleportAt(move) {
			return true, false
		}
		if s.canContinueAirborneMotion(sess, move.X, move.Y, move.Z) {
			sess.teleportTravelPending.position = [3]float64{move.X, move.Y, move.Z}
			return true, false
		}
	}
	if tracked && sess.travelMotion.fluid && !move.OnGround {
		return true, false
	}
	sameHeight := from.Y == move.Y
	if move.OnGround {
		// A ground report between takeoff and the first tracker pass
		// changes contact for that pass, even over air. Positive travel
		// clears contact on the following physics step.
		if tracked && sess.supportMotionPending == supportMotionOnTakeoff && s.canContinueAirborneMotion(sess, move.X, move.Y, move.Z) {
			if motion, ok := s.entities.playerTravelMotion(eid); ok && motion[1] > 0 {
				return true, false
			}
		}
		if sameHeight && from.OnGround {
			return true, sess.supportMotionPending == supportMotionNextFrame || !tracked
		}
		if !from.OnGround && move.Y <= from.Y && (tracked || !sameHeight) {
			supported := s.supportedPlayerMotionAt(sess, move.X, move.Y, move.Z)
			return sameHeight || supported, supported
		}
		return sameHeight, sameHeight
	}
	if tracked && sameHeight && (from.OnGround || sess.supportMotionPending == supportMotionNextFrame) && s.supportedPlayerMotionAt(sess, move.X, move.Y, move.Z) {
		return true, true
	}
	// A short descent can hit support before the next position report.
	// Keep that travel record when the client closes the remaining gap.
	if !from.OnGround || tracked && sess.supportMotionPending == supportMotionOnDescent && move.Y <= from.Y {
		if _, hasMotion := s.entities.playerTravelMotion(eid); hasMotion {
			return s.canContinueAirborneMotion(sess, move.X, move.Y, move.Z) ||
				s.playerFluidTravelAt(sess, move.X, move.Y, move.Z), false
		}
	}
	return false, false
}

type playerTakeoff struct {
	impulse [3]float64
}

// supportedPlayerTakeoffOwned resolves takeoff from the previous grounded
// pose. The client still supplies the next position.
func (s *Server) supportedPlayerTakeoffOwned(sess *Session, from, to frontend.Movement) playerTakeoff {
	mode := sess.mode()
	if sess.dead || sess.flying || sess.fallFlying || sess.swimming || mode == GameModeSpectator {
		return playerTakeoff{}
	}
	if !sess.travelGrounded(from) && !s.playerHasFootSupportAt(sess, from.X, from.Y, from.Z) {
		return playerTakeoff{}
	}
	factor := float32(1)
	// Honey changes the takeoff factor at the feet or on the block below.
	for _, y := range [...]float64{from.Y, from.Y - .5} {
		pos := world.Pos{X: int(math.Floor(from.X)), Y: int(math.Floor(y)), Z: int(math.Floor(from.Z))}
		if name, _ := world.StateOwner(sess.world().GetBlock(pos)); name == "honey_block" {
			factor = .5
			break
		}
	}
	const name = "jump_strength"
	e, base, ok := s.attrInstance(&dataEntity{sess: sess}, name)
	if !ok {
		return playerTakeoff{}
	}
	var takeoff playerTakeoff
	strength := float32(factor * float32(sanitizeAttributeValue(name, attrValue(base, e.AttrMods[name]))))
	if id, ok := MobEffectID("jump_boost"); ok {
		if effect, active := sess.effects[id]; active {
			boost := float32(0.1 * (float32(effect.amplifier) + 1))
			strength += boost
		}
	}
	if strength > 1e-5 {
		takeoff.impulse[1] = float64(strength)
		if sess.sprinting {
			yaw := float64(from.Yaw * (math.Pi / 180))
			speed := sess.sprintJumpFactor(sess.world(), to)
			takeoff.impulse[0] = -0.2 * float64(mthSin(yaw)) * speed
			takeoff.impulse[2] = 0.2 * float64(mthCos(yaw)) * speed
		}
	}
	return takeoff
}

// startPlayerTravelMotionOwned establishes the ordinary travel tracker
// after a zero-motion sync. Supported cold joins also need a settling frame.
func (s *Server) startPlayerTravelMotionOwned(sess *Session, e *Entity, includeSupported bool) bool {
	pose := sess.position()
	if sess.ver.Protocol != ProtocolVersion || !s.canContinueAirborneMotion(sess, pose.X, pose.Y, pose.Z) {
		return false
	}
	if !includeSupported && s.playerHasFootSupportAt(sess, pose.X, pose.Y, pose.Z) {
		return false
	}
	if !s.entities.claimPlayerTravelMotion(e.ID, pose.OnGround) {
		return false
	}
	sess.supportMotionPending = supportMotionOnDescent
	if includeSupported && pose.OnGround && s.playerHasFootSupportAt(sess, pose.X, pose.Y, pose.Z) {
		sess.supportMotionPending = supportMotionNextFrame
	}
	sess.trackedBodyEntityID = e.ID
	sess.trackedBodyPosition = [3]float64{e.X, e.Y, e.Z}
	return true
}

// trackCommandTeleport replaces the live pose and retires the previous
// fall together. Leave the last sent angles, ground flag and position in
// place until the next interval, even if another command arrives first.
func (m *Manager) trackCommandTeleport(sess *Session, pose frontend.Movement) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.byID[sess.entityID.Load()]
	if e == nil || e.javaPlayer != sess || !e.syncInit || sess.dead {
		return false
	}
	if e.playerBodyTracker() == nil {
		sess.trackedBodyPosition = [3]float64{e.X, e.Y, e.Z}
	}
	sess.trackedBodyEntityID = e.ID
	e.updatePlayerTakeoffMotion(&sess.travelMotion, [3]float64{}, false)
	e.X, e.Y, e.Z = pose.X, pose.Y, pose.Z
	e.Yaw, e.Pitch, e.HeadYaw = pose.Yaw, pose.Pitch, pose.Yaw
	e.Grounded = pose.OnGround
	return true
}

func (sess *Session) scheduleTeleportTravelMotion(x, y, z float64) {
	if sess.gone() || sess.ver.Protocol != ProtocolVersion || sess.riding.Load() != 0 {
		return
	}
	sess.supportMotionPending = supportMotionAfterTeleport
	sess.teleportTravelPending = playerTeleportTravel{
		position: [3]float64{x, y, z},
		syncNext: sess.teleportNext.Load(),
	}
}

func (s *Server) startTeleportTravelMotionWhenReadyOwned(sess *Session, e *Entity) {
	x, y, z, _, _, onGround := sess.Pos()
	// Privileged teleports can exceed ordinary movement bounds.
	pending := sess.teleportTravelPending
	if pending.syncNext != sess.teleportNext.Load() || pending.position != [3]float64{x, y, z} ||
		sess.gone() || sess.sleeping.Load() ||
		math.Abs(x) > 3.0e7 || math.Abs(y) > 2.0e7 || math.Abs(z) > 3.0e7 {
		sess.supportMotionPending = supportMotionNone
		return
	}
	cx, cz := chunkCenterAt(x, z)
	// Support and descent can read across the destination column border.
	// Let scheduled window preparation generate missing terrain.
	if d := sess.dimension(); d == nil || !chunkSpawnReady(d, cx, cz) {
		return
	}
	sess.supportMotionPending = supportMotionNone
	if e.playerBodyTracker() != nil {
		// A command can arrive between tracker intervals. Even on solid
		// support, apply the first gravity step after the tracker pass.
		if s.canContinueAirborneMotion(sess, x, y, z) && s.entities.claimPlayerTravelMotion(e.ID, onGround) {
			sess.supportMotionPending = supportMotionOnDescent
		}
		return
	}
	if s.startPlayerTravelMotionOwned(sess, e, false) {
		// The absolute sync already established the observer pose.
		e.wasOnGround = onGround
	}
}

// canContinueAirborneMotion selects ordinary air travel.
func (s *Server) canContinueAirborneMotion(sess *Session, x, y, z float64) bool {
	if sess.dead || sess.flying || sess.fallFlying || sess.swimming || sess.mode() == GameModeSpectator {
		return false
	}
	d := sess.dimension()
	return d != nil && d.w != nil &&
		!sess.touchesTravelFluid(d.w, s.playerBodyBox(sess, x, y, z))
}

// playerTravelEffect reads the effect for the living frame. The world clock
// can reach expiry before the later notification pass promotes a hidden effect.
func playerTravelEffect(sess *Session, id int32, now int64) (mobEffectInst, bool) {
	sess.effMu.Lock()
	defer sess.effMu.Unlock()
	effect, ok := sess.effects[id]
	if ok && effect.expiry >= 0 && effect.expiry <= now && effect.hidden != nil {
		effect = *effect.hidden
	}
	return effect, ok && (effect.expiry < 0 || effect.expiry > now)
}

func (s *Server) playerVerticalForces(sess *Session, body *Entity, effectFrame int64) livingVerticalForces {
	forces := livingVerticalForces{drag: livingVerticalDrag}
	if !body.NoGravity {
		const name = "gravity"
		forces.gravity = 0.08
		if e, base, ok := s.attrInstance(&dataEntity{sess: sess}, name); ok {
			forces.gravity = sanitizeAttributeValue(name, attrValue(base, e.AttrMods[name]))
		}
	}
	_, forces.slowFalling = playerTravelEffect(sess, effectSlowFalling, effectFrame)
	if levitation, ok := playerTravelEffect(sess, effectLevitation, effectFrame); ok {
		forces.levitationTarget = 0.05 * (float64(levitation.amplifier) + 1)
	}
	return forces
}

func (s *Server) supportedPlayerMotionAt(sess *Session, x, y, z float64) bool {
	return s.canContinueAirborneMotion(sess, x, y, z) && s.playerHasFootSupportAt(sess, x, y, z)
}

// The first player tick with positive fall distance records the current
// position. The movement packet that added the distance may already have
// carried the player below the advancement's minimum start height.
func (s *Server) trackPlayerFallStart(sess *Session) {
	if sess.dead || sess.fallStart || sess.fallDistance <= 0 {
		return
	}
	_, y, _, _, _, _ := sess.Pos()
	sess.fallStart = true
	sess.fallStartY = y
	if sess.explodeImpact != nil {
		if sess.explodeImpact[1] <= y {
			s.fireFallAfterExplosion(sess, sess.explodeImpact[1], y, sess.explodeCause)
		}
		sess.explodeImpact = nil
		sess.explodeCause = 0
	}
}

func (s *Server) resetPlayerFallDistance(sess *Session, y float64) {
	if sess.fallStart && sess.health > 0 {
		s.fireFallFromHeight(sess, sess.fallStartY, y)
	}
	sess.fallStart = false
	sess.fallDistance = 0
}

// The fall reset ray treats cobwebs, berry bushes and climbable blocks as
// whole cells, even when their collision shapes occupy only a thin face.
func playerFallResetRayHits(d *dimension, from, to [3]float64) bool {
	lengthSquared := dist2(from, to)
	if d == nil || lengthSquared < 1 {
		return false
	}
	if lengthSquared > 64 {
		scale := 8 / math.Sqrt(lengthSquared)
		for axis := range from {
			to[axis] = from[axis] + float64((to[axis]-from[axis])*scale)
		}
	}
	shape := func(block world.Block, _ world.Pos) []cellBox {
		name, _ := world.StateOwner(block)
		if name != "cobweb" && name != "sweet_berry_bush" && !blockInTag("climbable", name) {
			return nil
		}
		return []cellBox{{0, 0, 0, 1, 1, 1}}
	}
	return !clipLevel(d, from, to, shape, clipFluidWater).miss
}

func (s *Server) resetClimbablePlayerFall(sess *Session, w *world.World, x, y, z float64) {
	if (sess.fallDistance == 0 && !sess.fallStart) || sess.dead || sess.inWater || sess.inLava ||
		sess.riding.Load() != 0 || sess.mode() == GameModeSpectator {
		return
	}
	if playerClimbableAt(sess, w, x, y, z) != "" {
		s.resetPlayerFallDistance(sess, y)
	}
}

// playerClimbableAt also recognizes an open hatch aligned with the ladder below.
func playerClimbableAt(sess *Session, w *world.World, x, y, z float64) string {
	if sess.mode() == GameModeSpectator {
		return ""
	}
	pos := world.Pos{X: int(math.Floor(x)), Y: int(math.Floor(y)), Z: int(math.Floor(z))}
	block := w.GetBlock(pos)
	name, _ := world.StateOwner(block)
	if sess.fallFlying && blockInTag("can_glide_through", name) {
		return ""
	}
	if blockInTag("climbable", name) {
		return name
	}
	if !blockInTag("trapdoors", name) {
		return ""
	}
	if open, _ := world.StateProperty(block, "open"); open != "true" {
		return ""
	}
	pos.Y--
	ladder := w.GetBlock(pos)
	if name, _ := world.StateOwner(ladder); name != "ladder" {
		return ""
	}
	hatchFacing, _ := world.StateProperty(block, "facing")
	ladderFacing, _ := world.StateProperty(ladder, "facing")
	if hatchFacing == ladderFacing {
		return name
	}
	return ""
}

func clampPlayerClimbableMotion(motion [3]float64, climbable string, sneaking bool) [3]float64 {
	if climbable == "" {
		return motion
	}
	const limit = float64(float32(0.15))
	motion[0] = max(-limit, min(limit, motion[0]))
	motion[1] = max(-limit, motion[1])
	motion[2] = max(-limit, min(limit, motion[2]))
	if sneaking && climbable != "scaffolding" && motion[1] < 0 {
		motion[1] = 0
	}
	return motion
}

type playerHorizontalCollision struct {
	blockedX, blockedZ bool
	rise               bool
}

func (collision playerHorizontalCollision) clearBlockedAxes(motion *[3]float64) {
	if collision.blockedX {
		motion[0] = 0
	}
	if collision.blockedZ {
		motion[2] = 0
	}
}

func (s *Server) playerHorizontalCollisionAt(sess *Session, x, y, z float64, motion [3]float64, climbable bool) (playerHorizontalCollision, float64) {
	d := sess.dimension()
	box := s.playerBodyBox(sess, x, y, z)
	_, clipped := s.clipPlayerTravelMove(sess, d, box, motion)
	const epsilon = float64(float32(1e-5))
	collision := playerHorizontalCollision{
		blockedX: math.Abs(motion[0]-clipped[0]) >= epsilon,
		blockedZ: math.Abs(motion[2]-clipped[2]) >= epsilon,
	}
	if climbable && (collision.blockedX || collision.blockedZ) {
		collision.rise = playerClimbableAt(sess, d.w, x+clipped[0], y+clipped[1], z+clipped[2]) != ""
	}
	return collision, clipped[1]
}

func (s *Server) advanceJavaTravelMotionOwned(sess *Session, e *Entity, effectFrame int64) {
	x, y, z, _, _, _ := sess.Pos()
	ordinary := s.canContinueAirborneMotion(sess, x, y, z)
	pendingDescent := sess.supportMotionPending == supportMotionOnDescent
	horizontalDrag := float32(livingAirHorizontalDrag)
	var forces livingVerticalForces
	if ordinary {
		forces = s.playerVerticalForces(sess, e, effectFrame)
		const name = "air_drag_modifier"
		if body, base, ok := s.attrInstance(&dataEntity{sess: sess}, name); ok {
			modifier := float32(sanitizeAttributeValue(name, attrValue(base, body.AttrMods[name])))
			forces.drag = float64(livingAirDrag(float32(livingVerticalDrag), modifier))
			horizontalDrag = livingAirDrag(horizontalDrag, modifier)
		}
	}
	advancing := !e.Grounded || pendingDescent || forces.levitationTarget > 0 || e.MotionY > 0
	var motion [3]float64
	var tracked bool
	var climbable string
	if ordinary && (advancing || e.MotionX != 0 || e.MotionZ != 0) {
		motion, tracked = s.entities.playerTravelMotion(e.ID)
		if !advancing && tracked {
			// Residual motion keeps a grounded player travelling even at the support face.
			advancing = true
			pendingDescent = true
		}
		if advancing {
			climbable = playerClimbableAt(sess, sess.world(), x, y, z)
			motion = clampPlayerClimbableMotion(clearSmallPlayerVelocity(motion), climbable, sess.sneaking)
		}
	}
	var clippedY float64
	var collision playerHorizontalCollision
	var honeyContact bool
	moveY := motion[1]
	contactY := y
	if tracked {
		if multiplier := sess.travelMotion.stuckSlowdown; multiplier != 0 {
			s.entities.resetPlayerTravelVelocity(e.ID)
			sess.travelMotion.stuckSlowdown = 0
			moveY = min(moveY*multiplier, 0)
			motion = [3]float64{}
		}
		if motion[0] != 0 || motion[2] != 0 {
			collision, clippedY = s.playerHorizontalCollisionAt(sess, x, y, z, motion, climbable != "")
		} else if moveY != 0 {
			clippedY = s.clipPlayerVerticalMove(sess, x, y, z, moveY)
		}
		if clippedY != 0 && sess.ver.Protocol == ProtocolVersion && sess.active.Load() && s.wpLocatorBar(sess) {
			s.wpMoveSource(e, &[3]float64{x, y + clippedY, z})
			sess.wpRestoreSource = true
		}
		contactY += min(clippedY, 0)
		contact := s.playerStuckBlocks(sess, [3]float64{x, y, z}, [3]float64{x, contactY, z})
		// Powder only sticks when the move ends with the feet in it.
		contact.powder = playerFeetInPowder(sess, x, contactY, z)
		s.recordPlayerStuckContact(sess, contact, y, true, sess.lastDelta)
		honeyContact = contact.honey
	} else {
		s.resetStationaryPlayerPowderFall(sess)
	}
	wasGrounded := e.Grounded
	if wasGrounded && tracked && (motion[0] != 0 || motion[2] != 0) {
		const name = "friction_modifier"
		modifier := 1.0
		if body, base, ok := s.attrInstance(&dataEntity{sess: sess}, name); ok {
			modifier = sanitizeAttributeValue(name, attrValue(base, body.AttrMods[name]))
		}
		surface := float32(entityFrictionBelow(sess.world(), x, y, z))
		loss := float32((1 - surface) * float32(modifier))
		horizontalDrag *= max(0, min(1, 1-loss))
	}
	if tracked && moveY < 0 && clippedY != moveY {
		gravity := forces.effectiveGravity(moveY)
		var rebound float64
		if !sess.sneaking && -moveY >= gravity {
			if foot, ok := s.findPlayerFootSupportAt(sess, x, y+clippedY, z, true); ok {
				if bounce := blockBounceOf(sess.world().GetBlock(foot)); bounce > 0 {
					rebound = verticalReboundVelocity(moveY, clippedY, gravity, livingVerticalDrag, bounce)
				}
			}
		}
		// An ordinary jump can reach the floor between client reports.
		// Resolve the first contact just like a pending descent.
		if s.entities.settlePlayerTravelMotion(e.ID, forces, rebound, float64(horizontalDrag), &motion) {
			s.setPlayerTravelGroundedOwned(sess, true)
			if rebound > 0 {
				s.emitGameEvent(sess.dimension(), "bounce", x, y+clippedY, z, sess, "")
			}
			// A gap or a rebound admits another simulated move from the
			// same reported pose. On the face, residual horizontal motion
			// can keep travel active without a pending descent.
			if clippedY != 0 || rebound > 0 {
				sess.supportMotionPending = supportMotionOnDescent
			} else {
				sess.supportMotionPending = supportMotionNone
			}
			return
		}
	}
	if pendingDescent && (!ordinary || !tracked) {
		sess.supportMotionPending = supportMotionNone
	} else if sess.supportMotionPending == supportMotionNextFrame {
		sess.supportMotionPending = supportMotionNone
		if ordinary && s.playerHasFootSupportAt(sess, x, y, z) && s.entities.settlePlayerTravelMotion(e.ID, forces, 0, float64(horizontalDrag), nil) {
			s.setPlayerTravelGroundedOwned(sess, true)
			return
		}
		if ordinary && !advancing && e.MotionY == 0 {
			// If support disappeared at rest, apply the updated vertical
			// forces now. The next frame can descend once motion is nonzero.
			_, advancing = s.entities.playerTravelMotion(e.ID)
		}
	}
	if advancing {
		ceiling := tracked && moveY > 0 && clippedY != moveY
		s.entities.advancePlayerAirborneMotion(e.ID, forces, float64(horizontalDrag), ordinary, ceiling, climbable, collision)
		if honeyContact && !e.Grounded {
			s.applyPlayerHoneySlide(sess, contactY)
		}
		if wasGrounded && !e.Grounded {
			s.setPlayerTravelGroundedOwned(sess, false)
		}
	}
}

func (s *Server) setPlayerTravelGroundedOwned(sess *Session, grounded bool) {
	sess.posMu.Lock()
	changed := sess.onGround != grounded
	sess.onGround = grounded
	sess.posMu.Unlock()
	if changed {
		s.publishPlayerMovedOwned(&sess.playerRecord)
	}
}

// commitPlayerPoseOwned is also the teleport commit seam. It requires ownership
// and a validated finite pose; movement validation is intentionally separate
// because privileged teleports may enter blocks.
func (s *Server) commitPlayerPoseOwned(p *playerRecord, pose frontend.Movement) {
	s.commitPlayerPoseWithEffectsOwned(p, pose, false, false, playerTakeoff{}, nil)
	// The teleport seam played vanilla's absolute role, and
	// ServerEntity resets teleportDelay on every absolute send —
	// measured: the next forced absolute lands 401 gate-opens (802
	// ticks at the player's interval 2) after the teleport, while the
	// %60 periodic grid keeps its own phase. Regular movement does
	// not reset the clock, like vanilla's delta sends.
	if eid := p.entityID.Load(); eid != 0 {
		if e, ok := s.entities.GetPtr(eid); ok {
			e.teleportDelay = 0
		}
	}
}

func (s *Server) commitPlayerPoseWithEffectsOwned(p *playerRecord, pose frontend.Movement, trackBody, settleSupport bool, takeoff playerTakeoff, afterPosition func()) {
	// A move can change the ground flag during descent or briefly clear
	// it on a solid floor. Preserve the downward velocity
	// so tracking samples the report before the next collision.
	continueDescent := false
	if trackBody && p.java != nil && (p.java.supportMotionPending == supportMotionOnDescent || !pose.OnGround && settleSupport) {
		from := p.position()
		stationary := from.X == pose.X && from.Y == pose.Y && from.Z == pose.Z
		if stationary || p.java.supportMotionPending == supportMotionOnDescent && keepsPlayerDescent(from, pose) {
			motion, ok := s.entities.playerTravelMotion(p.entityID.Load())
			continueDescent = ok && motion[1] < 0
		}
	}
	// A tracked teleport and a same-frame move share one observer
	// update. Neither consumes the previous ground flag before that pass.
	deferGround := continueDescent || trackBody && p.java != nil && p.java.pendingTeleportAt(pose)
	p.setPosition(pose)
	if afterPosition != nil {
		afterPosition()
	}
	// More reports before the tracker runs replace the jump
	// position without applying the impulse again or consuming its sync.
	continuedTakeoff := false
	if p.java != nil {
		if p.java.dead || p.java.riding.Load() != 0 {
			trackBody, takeoff, continueDescent = false, playerTakeoff{}, false
		}
		continuedTakeoff = trackBody && !settleSupport && p.java.supportMotionPending == supportMotionOnTakeoff
		p.java.supportMotionPending = supportMotionNone
		if continueDescent {
			p.java.supportMotionPending = supportMotionOnDescent
		} else if trackBody && settleSupport {
			p.java.supportMotionPending = supportMotionNextFrame
		}
	}
	if eid := p.entityID.Load(); eid != 0 {
		retainMotion := settleSupport || continueDescent || continuedTakeoff
		e, ok := s.entities.updatePlayerPosePtr(eid, pose.X, pose.Y, pose.Z, pose.Yaw, pose.Pitch, trackBody, pose.OnGround, retainMotion, takeoff.impulse)
		if p.java == nil && ok {
			// A neutral avatar has no client-side chunk window. Reevaluate
			// each real viewer so range crossings pair/unpair immediately.
			s.sessions.Range(func(_, v any) bool { s.evalPair(v.(*Session), e); return true })
		}
		// Takeoff opens the tracker before gravity. Keep its position and
		// velocity baselines so an equal impulse need not be sent twice.
		tracked := trackBody && ok && e.playerBodyTracker() != nil
		if tracked && (takeoff.impulse[1] > 0 || continuedTakeoff) {
			p.java.supportMotionPending = supportMotionOnTakeoff
		} else if !tracked || (!deferGround && e.wasOnGround != pose.OnGround) {
			var motion [3]float64
			if trackBody {
				motion, _ = s.entities.playerTravelMotion(eid)
			}
			s.broadcastEntityPositionSync(p.java, eid, pose.X, pose.Y, pose.Z, pose.Yaw, pose.Pitch, pose.OnGround, motion, takeoff.impulse[1] > 0)
			if ok {
				// Keep the baseline for the separately sent head angle.
				lastHead := e.lastYHeadB
				s.latchSyncBaseline(e)
				e.lastYHeadB = lastHead
				if trackBody {
					p.java.trackedBodyEntityID = eid
					p.java.trackedBodyPosition = [3]float64{pose.X, pose.Y, pose.Z}
				}
			}
		}
	}
	s.publishPlayerMovedOwned(p)
}

// The block at takeoff can activate Soul Speed for the jump, even if
// the destination is a different slowing block. Entering soul sand
// mid-jump does not grant that benefit to the current impulse.
func (sess *Session) sprintJumpFactor(w *world.World, to frontend.Movement) float64 {
	factor := float32(entitySpeedFactor(w, to.X, to.Y, to.Z))
	if factor == 1 {
		return 1
	}
	efficiency := sess.sessAttr("movement_efficiency", nil)
	// Round the interpolation to single precision before scaling motion.
	amount := float32(sanitizeAttributeValue("movement_efficiency", efficiency))
	return float64(factor + float32(amount*(1-factor)))
}
