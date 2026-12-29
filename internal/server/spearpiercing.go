package server

import (
	"math"

	"mc-go/internal/world"
)

// Player Action 7 is a single main-hand jab. The listener allows a
// five-tick lead for minimum charge, but damage uses the actual charge.
func (s *Server) pierceWithSpear(sess *Session) {
	if sess.mode() == GameModeSpectator {
		return
	}
	held := sess.heldStack()
	name, _ := itemNameOf(held.ID)
	if _, ok := kineticWeaponMetadata[name]; !ok || float32(sess.attackTicker+5) < sess.heldAttackDelayTicks() {
		return
	}
	scale := float32(1)
	if sess.useFlags != useActive {
		scale = sess.attackScale()
	}
	damage := sess.scaledAttackDamage(scale)
	source := &damageInfo{typeName: "spear", cause: sess.entityID.Load(), direct: sess.entityID.Load()}
	x, y, z, yaw, pitch, _ := sess.Pos()
	dir := viewVector(pitch, yaw)
	targets := s.piercingTargets(sess, dir)
	for _, target := range targets {
		e := target.entity
		kind, _ := EntityTypeName(e.Type)
		amount := damage + float32(scale*enchantDamageBonus(held, kind))
		var dealt float32
		if target.player != nil {
			dealt = s.piercePlayer(sess, target.player, e, amount, name, yaw)
		} else {
			dealt = s.spearDamage(sess, e, name, amount, source)
			if !s.mobInvulnerableTo(e, "player_attack", source) && s.pushSpearTarget(e, dir[0], dir[2]) {
				s.broadcastEntityMotion(e.Dim, e.ID, e.MotionX, e.MotionY, e.MotionZ)
			}
		}
		// Even a creative player consumes durability on contact.
		if dealt > 0 || target.player != nil {
			s.attackWear(sess)
			s.damageIndicators(e.ID, dealt, target.dims)
		}
		if sess.mode() != GameModeCreative {
			sess.addExhaustion(.1)
		}
	}
	sess.attackTicker = 0
	sound := "item.spear"
	if name == "wooden_spear" {
		sound = "item.spear_wood"
	}
	// One impact for the entire line. The attacker plays the swing locally.
	if len(targets) > 0 {
		s.playSoundSrc(sess.dimName(), x, y, z, soundEventIDs[sound+".hit"], 7, 1, 1, nil)
	}
	s.playSoundSrc(sess.dimName(), x, y, z, soundEventIDs[sound+".attack"], 7, 1, 1, sess)
	s.broadcastEntityAnimation(sess, sess.entityID.Load(), animSwingMainArm)
}

type piercingTarget struct {
	entity *Entity
	player *Session
	dims   [2]float64
}

// Clip from the eye, even though a jab cannot damage targets within the
// first two blocks. A solid wall in that interval still stops the spear.
func (s *Server) piercingTargets(sess *Session, dir [3]float64) []piercingTarget {
	x, y, z, _, _, _ := sess.Pos()
	pose := playerDesiredPose(sess)
	if player, ok := s.entities.Get(sess.entityID.Load()); ok {
		pose = player.Pose
	}
	eye := [3]float64{x, y + float64(playerPoseEyeHeight(pose)*float64(s.playerEffectiveScale(&sess.playerRecord))), z}
	reach := 4.5
	if sess.mode() == GameModeCreative {
		reach = 6.5
	}
	forward := float64(dir[0]*sess.lastDelta[0]) + float64(dir[1]*sess.lastDelta[1]) + float64(dir[2]*sess.lastDelta[2])
	reach += math.Max(0, forward)
	var start, end [3]float64
	for i := range eye {
		start[i] = eye[i] + 2*dir[i]
		end[i] = eye[i] + float64(reach*dir[i])
	}
	d := sess.dimension()
	obstacle := clipLevel(d, eye, end, func(state world.Block, p world.Pos) []cellBox {
		return s.worldCollisionShapeAt(d, state, p)
	}, clipFluidNone)
	if !obstacle.miss {
		if dist2(eye, obstacle.loc) < dist2(eye, start) {
			return nil
		}
		end = obstacle.loc
	}
	intersects := func(e *Entity, dims [2]float64) bool {
		return segmentHitsBoxMargin(start[0], start[1], start[2], end[0], end[1], end[2], e.X, e.Y, e.Z, dims[0], dims[1], .125)
	}
	var targets []piercingTarget
	for _, e := range s.entities.Live() {
		if !e.Living || e.Dying || e.Dim != d.name {
			continue
		}
		dims := entityBBDims(e)
		if intersects(e, dims) {
			targets = append(targets, piercingTarget{entity: e, dims: dims})
		}
	}
	// Player records own health and pose independently of living mobs.
	// Walk sessions once, and only check team membership on a ray hit.
	if !s.gameRuleBool("minecraft:pvp") {
		return targets
	}
	s.sessions.Range(func(_, value any) bool {
		victim := value.(*Session)
		if victim == sess || !victim.gameplayTickReady() || victim.dead || victim.mode() == GameModeSpectator || victim.dimension() != d {
			return true
		}
		e, ok := s.entities.GetPtr(victim.entityID.Load())
		if !ok || e.Dim != d.name {
			return true
		}
		half, height := s.playerCollisionDims(&victim.playerRecord)
		dims := [2]float64{half * 2, height}
		if intersects(e, dims) && s.canPiercePlayer(sess, victim) {
			targets = append(targets, piercingTarget{entity: e, player: victim, dims: dims})
		}
		return true
	})
	return targets
}

// Passengers of the same vehicle and allies without friendly fire
// do not count as contacts, even for impact sounds or durability.
func (s *Server) canPiercePlayer(attacker, victim *Session) bool {
	if mount := attacker.riding.Load(); mount != 0 && mount == victim.riding.Load() {
		return false
	}
	team := s.teamOf(attacker.getName())
	return team == nil || team.flags&1 != 0 || team != s.teamOf(victim.getName())
}

func (s *Server) piercePlayer(attacker, victim *Session, e *Entity, amount float32, weapon string, yaw float32) float32 {
	id := attacker.entityID.Load()
	src := damageSource{typeName: "spear", cause: id, direct: id}
	message := translatable("death.attack.spear", literal(victim.getName()), literal(attacker.getName()))
	dealt := s.damageWith(victim, amount, message, src)
	if dealt > 0 {
		s.firePlayerHurtEntity(attacker, "player", false, amount, weapon, false)
		attacker.addCustomStat("damage_dealt", int32(math.Round(float64(dealt*10))))
	}
	s.spearPlayerMotion(victim, e, yaw)
	return dealt
}

func (s *Server) spearPlayerMotion(victim *Session, e *Entity, yaw float32) {
	motion, grounded := playerMeleeMotion(victim, e)
	dir := viewVector(0, yaw)
	pushed := spearKnockbackMotion(motion, victim.armorKBResist(), dir[0], dir[2], grounded)
	s.sendPlayerAttackMotion(victim, e, motion, pushed)
}
