package server

import (
	"math"

	"mc-go/internal/world"
	"strings"

	"mc-go/internal/protocol"
)

// Entity animation ids (Entity Animation packet).
const (
	animSwingMainArm   = 0
	animSwingOffhand   = 3
	animCriticalEffect = 4
	animMagicCritical  = 5
)

// handleSwing broadcasts the arm swing animation to other players.
func (s *Server) handleSwing(sess *Session, p protocol.Packet) {
	hand, ok := s.readPlayVarIntBody(sess, p, "ServerboundSwingPacket", 2)
	if !ok {
		return
	}
	sess.recordPlayerAction()
	if sess.ver.Protocol == ProtocolVersion && !sess.beginWireSwing(hand) {
		return
	}
	anim := byte(animSwingMainArm)
	if hand == 1 {
		anim = animSwingOffhand
	}
	s.sendEntityAnimation(sess, sess.entityID.Load(), anim, sess.ver.Protocol == ProtocolVersion)
}

// broadcastEntityAnimation sends one Entity Animation to every other
// spawned play-stage session in the subject's dimension.
func (s *Server) broadcastEntityAnimation(except *Session, eid int32, anim byte) {
	s.sendEntityAnimation(except, eid, anim, false)
}

func (s *Server) sendEntityAnimation(except *Session, eid int32, anim byte, trackersOnly bool) {
	if eid == 0 {
		return
	}
	dim := dimOverworld
	if e, ok := s.entities.Get(eid); ok {
		dim = e.Dim
	}
	var b protocol.Buffer
	b.VarInt(eid)
	b.Byte(anim)
	body := b.Bytes()
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess == except || sess.state.Load() != StatePlay || !sess.spawned.Load() {
			return true
		}
		if sess.dimName() != dim {
			return true
		}
		if trackersOnly && sess.entityID.Load() != eid && !sess.tracksEntity(eid) {
			return true
		}
		_ = sess.write(sess.ids().PlayEntityAnimation, body)
		return true
	})
}

// A successful interact starts a server-side swing. The acting client
// receives it as well as the other players tracking that client.
func (s *Server) swingAfterEntityInteraction(sess *Session, hand int32) {
	if sess.ver.Protocol != ProtocolVersion {
		s.broadcastEntityAnimation(sess, sess.entityID.Load(), handSwingAnimation(hand))
		return
	}
	if sess.beginWireSwing(hand) {
		s.sendEntityAnimation(nil, sess.entityID.Load(), handSwingAnimation(hand), true)
	}
}

// handSwingAnimation is the animate-packet action player.swing sends:
// 0 for the main hand, 3 for the off hand.
func handSwingAnimation(hand int32) byte {
	if hand == 1 {
		return 3
	}
	return 0
}

func (sess *Session) beginWireSwing(hand int32) bool {
	if sess.wireSwingActive && sess.wireSwingAge >= 0 && sess.wireSwingAge < sess.wireSwingDuration()/2 {
		return false
	}
	sess.wireSwingActive = true
	sess.wireSwingAge = -1
	sess.wireSwingHand = hand
	return true
}

func (sess *Session) advanceWireSwing() {
	if !sess.wireSwingActive {
		return
	}
	sess.wireSwingAge++
	if sess.wireSwingAge >= sess.wireSwingDuration() {
		sess.wireSwingActive = false
	}
}

func (sess *Session) wireSwingDuration() int32 {
	slot := invSlotForHotbar(sess.held.Load())
	if sess.wireSwingHand == 1 {
		slot = slotOffhand
	}
	duration := sess.stackAt(slot).swingAnimationTicks()
	now := sess.effectNow()
	haste, hasHaste := sessEffect(sess, effectHaste, now)
	conduit, hasConduit := sessEffect(sess, effectConduitPower, now)
	if hasHaste || hasConduit {
		return duration - 1 - max(haste.amplifier, conduit.amplifier)
	}
	if fatigue, ok := sessEffect(sess, effectMiningFatigue, now); ok {
		return duration + 2*(fatigue.amplifier+1)
	}
	return duration
}

// Player Action statuses that are not block breaking.
const (
	actionDropStack  = 3
	actionDropItem   = 4
	actionReleaseUse = 5
	actionSwapHands  = 6
	actionStab       = 7
)

// handlePlayerActionExtras handles the non-digging Player Action
// statuses: drop item/stack and swap with offhand.
func (s *Server) handlePlayerActionExtras(sess *Session, p protocol.Packet) bool {
	r := protocol.NewPacketReader(p.Data)
	status, err := r.VarInt()
	if err != nil {
		return false
	}
	switch status {
	case actionDropStack, actionDropItem:
		if _, _, _, err := r.Position(); err != nil {
			return false
		}
		whole := status == actionDropStack
		s.dropHeld(sess, whole)
		return true
	case actionReleaseUse:
		sess.blocking.Store(false)
		// LivingEntity.stopUsingItem posts ITEM_INTERACT_FINISH
		// whenever a use was in progress — a sneaking user's
		// emission is dampened inside the listener.
		if sess.bowStartTick != 0 || sess.crossbowStartTick != 0 || sess.tridentStartTick != 0 {
			x, y, z, _, _, _ := sess.Pos()
			s.emitGameEvent(sess.dimension(), "item_interact_finish", x, y, z, sess, "")
		}
		s.releaseBow(sess)
		s.releaseTrident(sess)
		s.releaseCrossbow(sess)
		s.stopHeldUse(sess)
		sess.usingItemID = 0
		return true
	case actionStab:
		if sess.ver.Protocol == ProtocolVersion && sess.clientTerrainReady() && !sess.dead {
			s.pierceWithSpear(sess)
		}
		return true
	case actionSwapHands:
		s.swapHands(sess)
		return true
	}
	return false
}

// dropHeld throws the selected hotbar stack — all of it, or a single
// item — spawning the item entity and counting the drop stats.
func (s *Server) dropHeld(sess *Session, whole bool) {
	slot := invSlotForHotbar(sess.held.Load())
	sess.invMu.Lock()
	it := sess.inv[slot]
	if it.Empty() {
		sess.invMu.Unlock()
		return
	}
	out := it
	if !whole {
		out = it.withCount(1)
	}
	sess.inv[slot].Count -= out.Count
	if sess.inv[slot].Count <= 0 {
		sess.inv[slot] = ItemStack{}
	}
	if sess.ver.Protocol == ProtocolVersion {
		sess.invMu.Unlock()
		// PlayerAction drops are client-predicted. The throw, including
		// owner attribution, follows the same path as a player menu toss.
		s.throwPlayerStack(sess, out)
	} else {
		updated := sess.inv[slot]
		sess.invState.Add(1)
		s.dropItemLocked(sess, out)
		sess.invMu.Unlock()
		_ = s.sendContainerSlot(sess, slot, updated)
	}
	s.fireInventoryChanged(sess)
}

// swapHands swaps the held hotbar stack with the offhand stack.
func (s *Server) swapHands(sess *Session) {
	s.stopHeldUse(sess)
	slot := invSlotForHotbar(sess.held.Load())
	sess.invMu.Lock()
	sess.inv[slot], sess.inv[slotOffhand] = sess.inv[slotOffhand], sess.inv[slot]
	main := sess.inv[slot]
	off := sess.inv[slotOffhand]
	sess.invMu.Unlock()
	_ = s.sendContainerSlot(sess, slot, main)
	_ = s.sendContainerSlot(sess, slotOffhand, off)
}

// Unlike right-click interactions, ordinary melee includes the outer
// boundary. The native attack range stores the effective value as a float.
func (sess *Session) withinAttackRange(cx, cy, cz float64, bb [2]float64) bool {
	if sess.ver.Protocol != ProtocolVersion {
		x, y, z, _, _, _ := sess.Pos()
		return entityBoxDistanceSquared(x, y+1.62, z, cx, cy, cz, bb[0], bb[1]) <= 9
	}
	if !sess.server.borderContainsBlock(sess.dimName(), cx, cz) {
		return false
	}
	bounds := chestBoundsOf(sess)
	distance := entityBoxDistanceSquared(bounds.x, bounds.eyeY, bounds.z, cx, cy, cz, float64(float32(bb[0])), float64(float32(bb[1])))
	reach := float64(float32(playerEntityInteractionRange(sess))) + 3
	return math.Sqrt(distance) <= reach
}

func (s *Server) handleAttack(sess *Session, p protocol.Packet) {
	targetID, ok := s.readPlayVarIntBody(sess, p, "ServerboundAttackPacket", 0)
	if !ok {
		return
	}
	if sess.ver.Protocol == ProtocolVersion {
		// Until the replacement body is ready, even a self attack is
		// ignored. Malformed packets still fail decoding above.
		if !sess.interactionsOpen(s.TickCount()) {
			return
		}
		if sess.mode() != GameModeSpectator {
			sess.recordPlayerAction()
		}
		// Default spears use a Player Action jab or a held charge.
		name, _ := itemNameOf(sess.heldStack().ID)
		if _, spear := kineticWeaponMetadata[name]; spear {
			return
		}
	}
	s.attackEntity(sess, targetID)
}

func (s *Server) disconnectInvalidAttack(sess *Session) {
	reason := translatable("multiplayer.disconnect.invalid_entity_attacked")
	if sess.ver.Protocol == ProtocolVersion {
		sess.disconnectPlayAfterWrite(reason)
		return
	}
	s.disconnectWithComponent(sess, reason)
}

// attackEntity applies a targeted melee hit to one entity ID.
func (s *Server) attackEntity(sess *Session, targetID int32) {
	if sess.mode() == GameModeSpectator || sess.dead {
		return
	}
	if targetID == 0 {
		return
	}
	// Vanilla's handleAttack disconnects on an invalid target —
	// yourself, an ItemEntity, an ExperienceOrb, or a non-attackable
	// AbstractArrow — checked after the reach gate, so only an
	// in-range invalid attack kicks.
	if targetID == sess.entityID.Load() {
		if sess.ver.Protocol == ProtocolVersion {
			x, _, z, _, _, _ := sess.Pos()
			if !s.borderContainsBlock(sess.dimName(), x, z) {
				return
			}
		}
		s.disconnectInvalidAttack(sess)
		return
	}
	target := s.sessionByEntityID(targetID)
	if target == nil {
		// EnderDragonPart ids route to their dragon.
		if dr, part := s.dragonPartOf(targetID); dr != nil {
			if sess.ver.Protocol != ProtocolVersion || dr.Dim == sess.dimName() {
				s.attackDragonPart(sess, dr, part)
			}
			return
		}
		// The entity manager spans all levels. An ID retained through
		// a dimension change must not address the original level.
		e, ok := s.entities.Get(targetID)
		if !ok || (sess.ver.Protocol == ProtocolVersion && e.Dim != sess.dimName()) {
			return
		}
		name, _ := EntityTypeName(e.Type)
		arrow := name == "arrow" || name == "spectral_arrow" || name == "trident"
		invalidArrow := sess.ver.Protocol == ProtocolVersion && arrow && !entityTypeInTag(name, "redirectable_projectile")
		if name == "item" || name == "experience_orb" || invalidArrow {
			if sess.withinAttackRange(e.X, e.Y, e.Z, entityBBDims(&e)) {
				s.disconnectInvalidAttack(sess)
			}
			return
		}
		if !e.Living {
			if entityTypeInTag(name, "redirectable_projectile") {
				// Player.deflectProjectile runs ahead of the damage
				// math: a redirectable projectile takes AIM_DEFLECT —
				// delta := the attacker's look angle, owner := the
				// attacker — then PLAYER_ATTACK_NODAMAGE plays and the
				// attack returns before any hurt or knockback.
				if !sess.withinAttackRange(e.X, e.Y, e.Z, entityBBDims(&e)) {
					return
				}
				if ep, ok := s.entities.GetPtr(targetID); ok {
					s.deflectAimProjectile(sess, ep)
					sess.attackTicker = 0
					s.broadcastAttackSound(sess, sndAttackNodamage)
				}
				return
			}
			// A non-redirectable Projectile still can't be hurt —
			// hurtServer returns false — so the attack falls through
			// to the swing's failed-hurt arm: PLAYER_ATTACK_NODAMAGE.
			if projectileTickTypes[name] || hurtingProjectileTypes[name] {
				if !sess.withinAttackRange(e.X, e.Y, e.Z, entityBBDims(&e)) {
					return
				}
				sess.attackTicker = 0
				s.broadcastAttackSound(sess, sndAttackNodamage)
				return
			}
			// VehicleEntity takes its own hurt path — wobble metadata,
			// banked damage, break-and-drop — instead of LivingEntity
			// damage. The reach gate is the same bounding-box test.
			// EndCrystal.hurtServer takes the hit (remove + blast).
			if ep, ok := s.entities.GetPtr(targetID); ok && ep.crystal != nil {
				s.attackEndCrystal(sess, ep)
				return
			}
			if isVehicleEntityName(name) {
				bb := entityBBDims(&e)
				if !sess.withinAttackRange(e.X, e.Y, e.Z, bb) {
					return
				}
				plan := s.planAttack(sess)
				sess.attackTicker = 0
				s.preAttackSound(sess, plan)
				if ep, ok := s.entities.GetPtr(targetID); ok {
					s.vehicleHurt(sess, ep, plan.damage)
				}
				return
			}
		}
		if e.Living {
			bb := entityBBDims(&e)
			if !sess.withinAttackRange(e.X, e.Y, e.Z, bb) {
				return
			}
			plan := s.planAttack(sess)
			// Vanilla's enchanted-damage difference folds in scaled
			// linearly by the charge (f6 = scale * (enchanted - base)).
			plan.enchBonus = float32(plan.scale * enchantDamageBonus(sess.heldStack(), name))
			plan.damage += plan.enchBonus
			s.preAttackSound(sess, plan)
			sess.attackTicker = 0
			dmgType := "player_attack"
			if plan.smash {
				dmgType = "mace_smash"
			}
			// Vanilla's kill trigger reads the victim's worn gear before
			// dropAllDeathLoot clears the slots — capture the ominous
			// head flag before damageMob runs the death drops.
			headOminous := e.Equips[equipHelmet].Ominous
			hit := s.applyMobHit(&e, plan.damage, "player_attack", sess, &damageInfo{
				attackPush: true,
				typeName:   dmgType,
				cause:      sess.entityID.Load(),
				direct:     sess.entityID.Load(),
			})
			if name == "armor_stand" {
				if !hit.accepted {
					s.broadcastAttackSound(sess, sndAttackNodamage)
					return
				}
				// A wobble and a break both count as successful attacks.
				// Neither changes health or earns a living kill.
				if !hit.died {
					s.mobAttackKnockback(sess, e.ID, plan.scale)
					if fire := int32(sess.heldStack().enchLevel("fire_aspect")) * 80; fire > 0 && fire > e.FireTicks {
						// Burning becomes visible on the next living tick.
						s.entities.SetFireTicks(e.ID, fire)
					}
				}
				s.attackAftermath(sess, plan, e.ID, 0, bb)
				s.attackWearForMenu(sess, true)
				if stat, ok := CustomStatID("damage_dealt"); ok {
					sess.awardStat(statCustom, stat, 0)
				}
				sess.addExhaustion(.1)
				return
			}
			dealt, graced, died := hit.dealt, hit.graced, hit.died
			if dealt > 0 {
				// Melee lands on player_hurt_entity too: the direct
				// entity is the player and there's no projectile tag.
				// Vanilla's trigger reads the RAW damage amount, not
				// the health-capped value damageMob reports.
				mh, _ := itemNameOf(sess.heldStack().ID)
				s.firePlayerHurtEntity(sess, "player", false, plan.damage, mh, plan.smash)
				sess.addCustomStat("damage_dealt", int32(math.Round(float64(dealt*10))))
				// post_attack enchants run inside hurt after damage:
				// fire_aspect ignites the direct victim 4s/level.
				if fl := sess.heldStack().enchLevel("fire_aspect"); fl > 0 {
					s.igniteMob(&e, int32(80*fl))
				}
				if died {
					// killed:<type> lands inside die() on the
					// credited hurter, not at the hit site.
					s.onPlayerKilledMob(sess, e, headOminous)
				}
				if !graced {
					s.mobAttackKnockback(sess, e.ID, plan.scale)
				}
				if plan.smash {
					s.maceSmashAftermath(sess, e)
				}
				s.attackAftermath(sess, plan, e.ID, dealt, entityBBDims(&e))
			} else {
				s.broadcastAttackSound(sess, sndAttackNodamage)
			}
			s.attackWear(sess)
		}
		return
	}
	if target.dead || (sess.ver.Protocol == ProtocolVersion && target.dimName() != sess.dimName()) {
		return
	}
	tx, ty, tz, _, _, _ := target.Pos()
	size := [2]float64{0.6, 1.8}
	if sess.ver.Protocol == ProtocolVersion {
		body := chestBoundsOf(target)
		size = [2]float64{2 * body.half, body.height}
	}
	if !sess.withinAttackRange(tx, ty, tz, size) {
		return
	}
	sess.addExhaustion(0.1) // attacking costs hunger
	// damageWith wears the armor and applies the armor reduction
	// inside (vanilla's getDamageAfterArmorAbsorb); the attacker's
	// damage_dealt counts the post-absorb amount. The cooldown scale
	// is read before the ticker resets, as in vanilla's attack().
	plan := s.planAttack(sess)
	plan.enchBonus = float32(plan.scale * enchantDamageBonus(sess.heldStack(), "player"))
	plan.damage += plan.enchBonus
	s.preAttackSound(sess, plan)
	dmgType := "player_attack"
	if plan.smash {
		dmgType = "mace_smash"
	}
	dealt := s.damageWith(target, plan.damage, translatable("death.attack."+dmgType, literal(target.getName()), literal(sess.getName())), damageSource{
		typeName: dmgType,
		cause:    sess.entityID.Load(),
		direct:   sess.entityID.Load(),
	})
	if dealt > 0 {
		mh, _ := itemNameOf(sess.heldStack().ID)
		s.firePlayerHurtEntity(sess, "player", false, plan.damage, mh, plan.smash)
		if plan.smash {
			tx, ty, tz, _, _, grounded := target.Pos()
			s.maceSmashAftermath(sess, Entity{
				X: tx, Y: ty, Z: tz,
				Dim:      target.dimName(),
				ID:       target.entityID.Load(),
				Grounded: grounded,
			})
		}
	}
	sess.attackTicker = 0
	sess.addCustomStat("damage_dealt", int32(math.Round(float64(dealt*10))))
	if dealt > 0 {
		// fire_aspect's post_attack ignites the victim 4s/level — the
		// shared-flags byte picks up the on-fire bit.
		if fl := sess.heldStack().enchLevel("fire_aspect"); fl > 0 {
			target.fireTicks = 80 * int32(fl)
			s.broadcastSharedFlags(target)
		}
		s.playerAttackKnockback(sess, target, plan.scale)
		s.attackAftermath(sess, plan, target.entityID.Load(), dealt, [2]float64{0.6, 1.8})
	} else {
		s.broadcastAttackSound(sess, sndAttackNodamage)
	}
	// hurtEnemy + postHurtEnemy: the used stat and the weapon wear.
	s.attackWear(sess)
}

// Attack sound_event registry ids (vanilla 26.2). The wire value is
// the id + 1: SoundEvent packets carry a registry Holder, and holder
// ids are encoded one-based so zero can mean an inline event.
const (
	sndAttackCrit      int32 = 1302
	sndAttackKnockback int32 = 1303
	sndAttackNodamage  int32 = 1304
	sndAttackStrong    int32 = 1305
	sndAttackSweep     int32 = 1306
	sndAttackWeak      int32 = 1307
)

// attackPlan is the swing classification vanilla's Player.attack
// computes before damage lands: the cooldown scale, whether the hit is
// strong (>0.9), the sprint-knockback and crit flags, and the sweep
// flag a strong standing sword hit earns.
type attackPlan struct {
	scale  float32
	damage float32
	// enchBonus is the damage-component enchant fold f6 =
	// scale*(enchanted - base) vanilla adds to the hit — kept
	// separate because the sweep reads the pre-fold damage.
	enchBonus float32
	strong    bool
	sprintKb  bool
	crit      bool
	sweep     bool
	smash     bool
}

// planAttack mirrors Player.attack's prelude: scale read before the
// ticker resets, sprint knockback only on a strong hit, crit needing
// accumulated fall distance while airborne, sweep a strong non-crit
// non-sprint hit that lands while standing still with a sword.
func (s *Server) planAttack(sess *Session) attackPlan {
	scale := sess.attackScale()
	_, _, _, _, _, onGround := sess.Pos()
	strong := scale > 0.9
	sprintKb := sess.sprinting && strong
	crit := strong && sess.fallDistance > 0 && !onGround && !sess.sprinting
	// Vanilla's isSweepAttack checks the client-reported horizontal
	// movement stays under (movement speed * 2.5) squared; the base
	// move speed attribute is 0.1, so the bound is 0.0625.
	sweep := strong && !crit && !sprintKb && onGround && sess.lastHorizSq < 0.0625 && sess.heldIsSword()
	damage := sess.attackDamage()
	// MaceItem.getAttackDamageBonus adds the fall-scaled bonus to the
	// hit before the crit multiply — vanilla's order — and
	// canSmashAttack gates on fallDistance > 1.5 while airborne.
	smash := false
	if n, ok := itemNameOf(sess.heldStack().ID); ok && n == "mace" && sess.fallDistance > 1.5 && !onGround {
		smash = true
		damage += maceSmashBonus(sess.fallDistance)
	}
	if crit {
		damage *= 1.5
	}
	return attackPlan{
		scale:    scale,
		damage:   damage,
		strong:   strong,
		sprintKb: sprintKb,
		crit:     crit,
		sweep:    sweep,
		smash:    smash,
	}
}

// maceSmashBonus is vanilla MaceItem.getAttackDamageBonus's fall
// bonus (density/breach enchant modifiers not modeled): piecewise
// 4·fall under 3, 12+2·(fall-3) to 8, then 22+(fall-8).
func maceSmashBonus(fall float64) float32 {
	switch {
	case fall <= 3:
		return float32(4 * fall)
	case fall <= 8:
		return float32(12 + 2*(fall-3))
	default:
		return float32(22 + (fall - 8))
	}
}

// maceSmashAftermath is the hurtEnemy tail of a mace smash: the
// attacker's fall distance resets, the smash sound + level event
// 2013 particles play at the impact, and every living entity
// inside the victim's 3.5-radius blast takes the fall-proportional
// knockback — attacker and victim excepted.
func (s *Server) maceSmashAftermath(sess *Session, victim Entity) {
	if victim.Grounded {
		sess.extraFallParticles = true
	}
	snd := int32(960) // item.mace.smash_ground
	heavy := sess.fallDistance > 5
	if heavy {
		snd = 961 // item.mace.smash_ground_heavy
	}
	sess.fallDistance = 0
	sess.fallStart = false
	s.playSoundSrc(sess.dimName(), victim.X, victim.Y, victim.Z, snd, 6, 1.0, 1.0, nil)
	s.broadcastLevelEvent(victim.Dim, 2013, world.Pos{X: int(math.Floor(victim.X)), Y: int(math.Floor(victim.Y)), Z: int(math.Floor(victim.Z))}, 750)
	s.maceSmashKnockback(sess, victim, heavy)
}

// maceSmashKnockback pushes every living entity inside the victim's
// box inflated by SMASH_ATTACK_KNOCKBACK_RADIUS (3.5). Effective resistance
// and the pre-reset heavy-fall flag determine the horizontal impulse; affected
// targets also receive the measured fixed lift.
func (s *Server) maceSmashKnockback(sess *Session, victim Entity, heavy bool) {
	s.entities.mu.RLock()
	targets := make([]*Entity, 0, len(s.entities.byID))
	for _, e := range s.entities.byID {
		targets = append(targets, e)
	}
	s.entities.mu.RUnlock()
	for _, e := range targets {
		if !e.Living || e.Dying || e.ID == victim.ID || e.ID == sess.entityID.Load() || e.Dim != victim.Dim {
			continue
		}
		motion, apply := maceWaveMotion(
			[3]float64{e.MotionX, e.MotionY, e.MotionZ},
			[3]float64{e.X - victim.X, e.Y - victim.Y, e.Z - victim.Z},
			s.mobKnockbackResistance(e), heavy,
		)
		if !apply {
			continue
		}
		e.MotionX, e.MotionY, e.MotionZ = motion[0], motion[1], motion[2]
		s.entities.SetMotion(e.ID, e.MotionX, e.MotionY, e.MotionZ)
		s.broadcastEntityMotion(e.Dim, e.ID, e.MotionX, e.MotionY, e.MotionZ)
	}
}

// broadcastLevelEvent sends a Level Event packet (global effects /
// particles like the mace smash burst) to every spawned session in
// the dimension.
func (s *Server) broadcastLevelEvent(dim string, event int32, pos world.Pos, data int32) {
	s.broadcastLevelEventExcept(dim, event, pos, data, nil)
}

func (s *Server) broadcastLevelEventExcept(dim string, event int32, pos world.Pos, data int32, except *Session) {
	var lastProfile *javaProfile
	var body []byte
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess == except || sess.state.Load() != StatePlay || !sess.spawned.Load() || sess.dimName() != dim {
			return true
		}
		profile, err := sess.javaProfile()
		if err != nil {
			sess.closeQueue()
			return true
		}
		if profile != lastProfile {
			encoded, encodeErr := profile.encodeLevelEvent(event, pos, data)
			if encodeErr != nil {
				sess.closeQueue()
				return true
			}
			body = encoded
			lastProfile = profile
		}
		_ = sess.write(sess.ids().PlayLevelEvent, body)
		return true
	})
}

// preAttackSound plays the sprint-knockback sound vanilla emits ahead
// of the hit when a sprint hit lands strong.
func (s *Server) preAttackSound(sess *Session, plan attackPlan) {
	if plan.sprintKb {
		s.broadcastAttackSound(sess, sndAttackKnockback)
	}
}

// attackAftermath runs the post-hit tail of Player.attack: the sweep
// (neighbors hurt, sweep sound + particle), the crit/strong/weak sound
// and crit animation, then the damage-indicator hearts.
func (s *Server) attackAftermath(sess *Session, plan attackPlan, victimEID int32, dealt float32, victimBB [2]float64) {
	if plan.sweep {
		s.doSweepAttack(sess, victimEID, plan, victimBB)
	}
	switch {
	case plan.crit:
		s.broadcastAttackSound(sess, sndAttackCrit)
		s.broadcastEntityAnimation(nil, victimEID, animCriticalEffect)
	case !plan.sweep:
		if plan.strong {
			s.broadcastAttackSound(sess, sndAttackStrong)
		} else {
			s.broadcastAttackSound(sess, sndAttackWeak)
		}
	}
	s.damageIndicators(victimEID, dealt, victimBB)
}

func (s *Server) damageIndicators(victimEID int32, dealt float32, victimBB [2]float64) {
	if dealt > 2 {
		e, ok := s.entities.Get(victimEID)
		vx, vy, vz := e.X, e.Y+float64(victimBB[1])*0.5, e.Z
		if !ok {
			return
		}
		s.broadcastParticles(e.Dim, particleDamageIndicator, vx, vy, vz, 0.1, 0, 0.1, 0.2, int32(dealt*0.5))
	}
}

// doSweepAttack is vanilla's sweep: the sweep sound first, then every
// living entity inside the victim's bounding box inflated by (1, 0.25,
// 1) and within 3 blocks of the attacker takes scale damage and a 0.4
// knockback along the attacker's facing; the sweep particle lands one
// block ahead of the attacker at half bounding height.
func (s *Server) doSweepAttack(sess *Session, victimEID int32, plan attackPlan, victimBB [2]float64) {
	s.broadcastAttackSound(sess, sndAttackSweep)
	ax, ay, az, yaw, _, _ := sess.Pos()
	v, ok := s.entities.Get(victimEID)
	vx, vy, vz := ax, ay, az
	if ok {
		vx, vy, vz = v.X, v.Y, v.Z
	} else if target := s.sessionByEntityID(victimEID); target != nil {
		vx, vy, vz, _, _, _ = target.Pos()
	}
	hw := float64(victimBB[0])/2 + 1
	// doSweepAttack's per-victim damage is scale * enchantedDamage(
	// neighbor, 1 + sweeping_damage_ratio * attack damage) — the
	// sweeping_edge attribute is level/(level+1).
	sweepDmg := float32(1)
	if l := sess.heldStack().enchLevel("sweeping_edge"); l > 0 {
		sweepDmg += float32(float32(l) / float32(l+1) * (plan.damage - plan.enchBonus))
	}
	kx, kz := knockbackYaw(yaw)
	for _, e := range s.entities.All() {
		if !e.Living || e.ID == victimEID || e.ID == sess.entityID.Load() {
			continue
		}
		nb := entityBBDims(&e)
		if math.Abs(e.X-vx) > hw || math.Abs(e.Z-vz) > hw ||
			e.Y+float64(nb[1]) < vy-0.25 || e.Y > vy+float64(victimBB[1])+0.25 {
			continue
		}
		if float64((ax-e.X)*(ax-e.X))+float64((ay-e.Y)*(ay-e.Y))+float64((az-e.Z)*(az-e.Z)) >= 9 {
			continue
		}
		res := s.mobKnockbackResistance(&e)
		vName, _ := EntityTypeName(e.Type)
		dmg := plan.scale * (sweepDmg + enchantDamageBonus(sess.heldStack(), vName))
		headOminous := e.Equips[equipHelmet].Ominous
		dealt, graced, died := s.damageMob(&e, dmg, "player_attack", sess, &damageInfo{
			attackPush: true,
			typeName:   "player_attack",
			cause:      sess.entityID.Load(),
			direct:     sess.entityID.Load(),
		})
		if dealt > 0 {
			if !graced {
				// The hit applies the default 0.4 knockback away from
				// the attacker inside hurt, then the sweep's own 0.4
				// along the facing — each step halves the stored delta.
				mx, my, mz := knockDelta(e.MotionX, e.MotionY, e.MotionZ, mobHurtKnockbackStrength, res, ax-e.X, az-e.Z, e.Grounded)
				mx, my, mz = knockDelta(mx, my, mz, mobHurtKnockbackStrength, res, kx, kz, e.Grounded)
				s.entities.SetMotion(e.ID, mx, my, mz)
				s.broadcastEntityMotion(e.Dim, e.ID, mx, my, mz)
			}
			if died {
				s.onPlayerKilledMob(sess, e, headOminous)
			}
		}
	}
	// Same box test over player victims (LivingEntity covers them).
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other == sess || other.state.Load() != StatePlay ||
			other.mode() == GameModeCreative || other.mode() == GameModeSpectator || other.dead {
			return true
		}
		if other.entityID.Load() == victimEID {
			return true
		}
		ox, oy, oz, _, _, og := other.Pos()
		if math.Abs(ox-vx) > hw || math.Abs(oz-vz) > hw || oy < vy-0.25 || oy-1.8 > vy+0.25 {
			return true
		}
		if float64((ax-ox)*(ax-ox))+float64((ay-oy)*(ay-oy))+float64((az-oz)*(az-oz)) >= 9 {
			return true
		}
		sweepDmgP := plan.scale * (sweepDmg + enchantDamageBonus(sess.heldStack(), "player"))
		dealt := s.damageWith(other, sweepDmgP, translatable("death.attack.player", literal(other.getName()), literal(sess.getName())), damageSource{
			typeName: "player_attack",
			cause:    sess.entityID.Load(),
			direct:   sess.entityID.Load(),
		})
		if dealt > 0 {
			// Sweep kb is hurt-kb (away from the attacker) plus the
			// sweep push along the attacker's facing, folded by the
			// victim's knockback_resistance like every other push.
			ores := other.armorKBResist()
			mx, my, mz := knockDelta(0, 0, 0, 0.4, ores, ax-ox, az-oz, og)
			mx, my, mz = knockDelta(mx, my, mz, 0.4, ores, kx, kz, og)
			s.broadcastEntityMotion(other.dimName(), other.entityID.Load(), mx, my, mz)
		}
		return true
	})
	// A count of zero sends one directed sweep. The offsets retain
	// the float table results, including the sign on negative zero.
	angle := float64(yaw * float32(math.Pi/180))
	dx, dz := -float64(mthSin(angle)), float64(mthCos(angle))
	py := ay + chestBoundsOf(sess).height*.5
	s.broadcastParticles(sess.dimName(), particleSweepAttack, ax+dx, py, az+dz, dx, 0, dz, 0, 0)
}

// hurtYaw is the yaw of the damage direction (from the victim toward
// the attacker), matching the Hurt Animation convention.
// Player Input flag bits: 0x20 sneak; vanilla ignores the sprint bit
// here (sprint is player_command-driven).
const (
	inputSneak = 0x20
)

// Pose and sleeping position metadata, including the legacy input path.
const (
	metaPoseIndex        = 6
	metaPoseType         = 20
	metaSleepingPosIndex = 14
	metaSleepingPosType  = 11 // OPTIONAL_BLOCK_POS
	poseStanding         = 0
	poseSleeping         = 2
	poseSneaking         = 5
)

// handlePlayerInput records movement keys. A shift change alone cannot
// determine the player's pose, which also depends on headroom and flight.
func (s *Server) handlePlayerInput(sess *Session, p protocol.Packet) {
	if !s.checkFixedPlayBody(sess, p, "ServerboundPlayerInputPacket", 1) {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	flags, err := r.Byte()
	if err != nil {
		return
	}
	sess.lastPlayerInput = flags & 0x7f
	sneak := flags&inputSneak != 0
	jump := flags&0x10 != 0
	// lastClientInput WASD axes (Input record): x +1 left/-1 right,
	// z +1 forward/-1 backward, both-or-neither -> 0.
	sess.moveInputX = 0
	if flags&0x04 != 0 && flags&0x08 == 0 {
		sess.moveInputX = 1
	} else if flags&0x08 != 0 && flags&0x04 == 0 {
		sess.moveInputX = -1
	}
	sess.moveInputZ = 0
	if flags&0x01 != 0 && flags&0x02 == 0 {
		sess.moveInputZ = 1
	} else if flags&0x02 != 0 && flags&0x01 == 0 {
		sess.moveInputZ = -1
	}
	// Vanilla reads only the shift flag here; sprinting stays
	// player_command-driven.
	if sess.ver.Protocol != ProtocolVersion && jump && !sess.jumping {
		_, _, _, _, _, onGround := sess.Pos()
		if onGround && !sess.flying {
			sess.addCustomStat("jump", 1)
		}
		if s.GameMode == GameModeSurvival {
			sess.addExhaustion(0.05)
		}
	}
	sess.jumping = jump
	if sess.ver.Protocol == ProtocolVersion {
		if sess.interactionsOpen(s.TickCount()) {
			sess.recordPlayerAction()
			sess.setShiftKey(sneak)
		}
		return
	}
	if sneak && sess.riding.Load() != 0 {
		// Older versions retain the immediate dismount.
		s.dismount(sess)
	}
	if sneak == sess.sneaking {
		return
	}
	sess.sneaking = sneak
	pose := int32(poseStanding)
	if sneak {
		pose = poseSneaking
	}
	s.broadcastPose(sess, pose)
	s.broadcastSharedFlags(sess)
}

// Both player input and entity interactions supply the current Shift key.
// Pairing sees it immediately. Trackers get one dirty entry even if the
// key changes back before the player frame samples it for dismounting.
func (sess *Session) setShiftKey(down bool) {
	if sess.sneaking == down {
		return
	}
	sess.sneaking = down
	sess.queueSharedFlags()
}

// Input, gliding and effect changes can share a tracker update.
func (sess *Session) queueSharedFlags() {
	sess.sharedFlags.Store(uint32(playerSharedFlags(sess)))
	sess.sharedFlagsDirty = true
}

// broadcastPose sends the player's pose metadata to every play-stage
// session in their dimension (including the subject, like vanilla).
func (s *Server) broadcastPose(sess *Session, pose int32) {
	eid := sess.entityID.Load()
	if eid == 0 {
		return
	}
	dim := sess.dimName()
	var b protocol.Buffer
	b.VarInt(eid)
	b.Byte(metaPoseIndex)
	b.Byte(metaPoseType)
	b.VarInt(pose)
	b.Byte(0xFF)
	body := b.Bytes()
	cache := javaEntityBodyCache{}
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() {
			return true
		}
		if other.dimName() != dim {
			return true
		}
		if !other.tracksEntity(eid) && other.entityID.Load() != eid {
			return true
		}
		_ = cache.writeMetadata(other, mustEntityType("player"), body)
		return true
	})
}

// handlePlayerAbilities applies the client's flight toggle. Modes without
// flight cannot start flying, and protocol 776 sends no acknowledgement.
func (s *Server) handlePlayerAbilities(sess *Session, p protocol.Packet) {
	if !s.checkFixedPlayBody(sess, p, "ServerboundPlayerAbilitiesPacket", 1) {
		return
	}
	r := protocol.NewPacketReader(p.Data)
	flags, err := r.Byte()
	if err != nil {
		return
	}
	flying := flags&abilityFlagFlying != 0
	if flying && sess.mode() != GameModeCreative && sess.mode() != GameModeSpectator {
		flying = false
	}
	if flying == sess.flying {
		return
	}
	sess.flying = flying
	if sess.ver.Protocol != ProtocolVersion {
		_ = s.sendAbilities(sess)
	}
}

// handleChunkBatchReceived releases batch credit and applies the client's
// requested rate. The 26.2 sender spends fractional quota on its tick.
func (s *Server) handleChunkBatchReceived(sess *Session, p protocol.Packet) {
	if !s.checkFixedPlayBody(sess, p, "ServerboundChunkBatchReceivedPacket", 4) {
		return
	}
	rate, err := protocol.NewPacketReader(p.Data).Float()
	if err != nil {
		return
	}
	sess.sentMu.Lock()
	if sess.ver.Protocol == ProtocolVersion {
		if sess.desiredChunkRate == 0 {
			sess.burst = burstBatches
		} else {
			sess.burst = min(sess.burst+1, burstBatches)
		}
		sess.desiredChunkRate = clampChunkBatchRate(rate)
		if sess.burst == burstBatches {
			sess.chunkQuota = 1
		}
		// The next connection tick accrues the new rate before sending.
		sess.cool = 1
		s.markChunkTickActive(sess)
		sess.sentMu.Unlock()
		return
	}
	sess.burst = burstBatches
	sess.rate = chunkRate(rate)
	sess.interval = chunkInterval(rate)
	sess.cool = 0
	s.markChunkTickActive(sess)
	sess.sentMu.Unlock()
	_ = s.pumpChunks(sess)
}

// clientInfo is the subset of Client Information the server keeps.
type clientInfo struct {
	Locale              string
	ViewDistance        byte
	ChatVisibility      chatVisibility
	ChatColors          bool
	TextFiltering       bool
	SkinParts           byte
	MainHand            int32
	AllowServerListings bool
}

const (
	playerAppearanceHand byte = 1 << iota
	playerAppearanceSkin
)

var defaultClientAppearance = clientInfo{MainHand: 1}

func (info clientInfo) hatVisible() bool {
	return info.SkinParts&0x40 != 0
}

func (info clientInfo) appearanceChanges(previous clientInfo) byte {
	var fields byte
	if (info.MainHand == 0) != (previous.MainHand == 0) {
		fields |= playerAppearanceHand
	}
	if info.SkinParts != previous.SkinParts {
		fields |= playerAppearanceSkin
	}
	return fields
}

func (info clientInfo) appendAppearance(b *protocol.Buffer, fields byte) {
	if fields&playerAppearanceHand != 0 {
		b.Byte(15)   // player main hand
		b.VarInt(42) // HumanoidArm serializer
		var hand int32
		if info.MainHand != 0 {
			hand = 1
		}
		b.VarInt(hand)
	}
	if fields&playerAppearanceSkin != 0 {
		b.Byte(16)  // player model customization
		b.VarInt(0) // Byte serializer
		b.Byte(info.SkinParts)
	}
}

func (sess *Session) clientInfoSnapshot() clientInfo {
	sess.infoMu.Lock()
	defer sess.infoMu.Unlock()
	return sess.info
}

// flushPlayerAppearance sends the latest model settings in the dirty player
// metadata pass, including the initial nondefault settings from Configuration.
func (s *Server) flushPlayerAppearance(sess *Session) {
	fields := sess.appearanceDirty
	if fields == 0 {
		return
	}
	sess.appearanceDirty = 0
	var b protocol.Buffer
	sess.clientInfoSnapshot().appendAppearance(&b, fields)
	b.Byte(255)
	s.broadcastEntityMetadata(sess.entityID.Load(), b.Bytes())
}

const clientInformationPacket = "ServerboundClientInformationPacket"

// parseClientInfo returns the decoded settings and any trailing bytes in 776.
func parseClientInfo(data []byte, latest bool) (clientInfo, int, bool) {
	r := protocol.NewPacketReader(data)
	var locale string
	var err error
	readBool := r.Bool
	if latest {
		locale, err = readJavaString(r, 16)
		readBool = func() (bool, error) {
			value, err := r.Byte()
			return value != 0, err
		}
	} else {
		locale, err = r.String()
	}
	if err != nil || (!latest && len(locale) > 64) {
		return clientInfo{}, 0, false
	}
	view, err := r.Byte()
	if err != nil || (!latest && view > 32) {
		return clientInfo{}, 0, false
	}
	if latest {
		view = byte(max(minViewDistance, int(int8(view))))
	}
	chatMode, err := r.VarInt()
	if err != nil || chatMode < int32(chatVisibilityFull) || chatMode > int32(chatVisibilityHidden) {
		return clientInfo{}, 0, false
	}
	chatColors, err := readBool()
	if err != nil {
		return clientInfo{}, 0, false
	}
	skin, err := r.Byte()
	if err != nil {
		return clientInfo{}, 0, false
	}
	main, err := r.VarInt()
	if err != nil || (latest && (main < 0 || main > 1)) {
		return clientInfo{}, 0, false
	}
	textFiltering, err := readBool()
	if err != nil {
		return clientInfo{}, 0, false
	}
	allowListing, err := readBool()
	if err != nil {
		return clientInfo{}, 0, false
	}
	trailing := 0
	if latest {
		particles, err := r.VarInt()
		if err != nil || particles < 0 || particles > 2 {
			return clientInfo{}, 0, false
		}
		trailing = r.Remaining()
	}
	return clientInfo{
		Locale:              locale,
		ViewDistance:        view,
		ChatVisibility:      chatVisibility(chatMode),
		ChatColors:          chatColors,
		TextFiltering:       textFiltering,
		SkinParts:           skin,
		MainHand:            main,
		AllowServerListings: allowListing,
	}, trailing, true
}

func (sess *Session) chatMode() int32 {
	sess.infoMu.Lock()
	defer sess.infoMu.Unlock()
	return int32(sess.info.ChatVisibility)
}

func (sess *Session) clientSettings() clientInfo {
	sess.infoMu.Lock()
	defer sess.infoMu.Unlock()
	return sess.info
}

func (info clientInfo) showsHat() bool { return info.SkinParts&0x40 != 0 }

func (sess *Session) showsHat() bool {
	return sess.clientSettings().showsHat()
}

// handleClientInfo stores the client's settings packet.
//
// A view distance that changes mid-game widens or narrows the window the
// player is being sent, and the real server acts on it at once:
// measured on 26.2, a client that has announced nothing is sent the
// default window and is given the whole of a larger one the moment its
// Client Information arrives (329 columns for a view distance of 8,
// where the default window is 49), and asking for a smaller distance
// again takes the excess away.
func (s *Server) handleClientInfo(sess *Session, p protocol.Packet) {
	latest := sess.ver.Protocol == ProtocolVersion
	info, trailing, valid := parseClientInfo(p.Data, latest)
	if !valid || trailing != 0 {
		if latest {
			s.disconnectPlayDecodeError(sess, p.ID, clientInformationPacket, trailing)
		}
		return
	}
	before := sess.viewRadius(s.currentViewDistance())
	hat := info.hatVisible()
	hatChanged := false
	sess.infoMu.Lock()
	if sess.state.Load() == StatePlay {
		sess.appearanceDirty |= info.appearanceChanges(sess.info)
		hatChanged = hat != sess.info.hatVisible()
	}
	sess.info = info
	sess.infoMu.Unlock()
	if hatChanged {
		s.broadcastPlayerInfoHat(sess, hat)
	}
	if sess.viewRadius(s.currentViewDistance()) == before || sess.state.Load() != StatePlay {
		return
	}
	x, _, z, _, _, _ := sess.Pos()
	cx, cz := chunkCenterAt(x, z)
	_ = s.sendWindow(sess, cx, cz)
}

// viewRadius returns the effective streamed-window radius: the server's
// view distance capped by the client's requested distance.
//
// A client that never sent Client Information is read as asking for the
// smallest distance the protocol allows, which is what the real server
// falls back to: measured on 26.2, a scripted client that announces
// nothing is sent the same 49 columns as one that asks for a view
// distance of 2, and a client asking for 3 is sent 81 - so the fallback
// is 2 and not the smallest window mc-go used to send.
func (sess *Session) viewRadius(serverVD int) int {
	// Clamping the client request can never produce a smaller
	// value. This cap is independent of concurrent settings changes.
	if serverVD > 0 && serverVD <= minViewDistance {
		return serverVD
	}
	sess.infoMu.Lock()
	v := int(sess.info.ViewDistance)
	sess.infoMu.Unlock()
	if v < minViewDistance {
		v = minViewDistance
	}
	if serverVD > 0 && v > serverVD {
		v = serverVD
	}
	if v < 1 {
		v = 1
	}
	return v
}

// sprintKnockbackHit reports whether this swing is vanilla's sprint
// knockback hit (scale > 0.9 while sprinting); it must be evaluated
// before the cooldown ticker resets.
func sprintKnockbackHit(sess *Session, scale float32) bool {
	return sess.sprinting && scale > 0.9
}

// knockbackYaw returns the facing unit vector vanilla aims the sprint
// bonus along: (sin(yaw), -cos(yaw)) with yaw in degrees.
func knockbackYaw(yaw float32) (float64, float64) {
	r := float64(yaw) * math.Pi / 180
	return math.Sin(r), -math.Cos(r)
}

// mobAttackKnockback applies vanilla's knockback steps to a living
// mob victim: the default 0.4 push away from the attacker from inside
// hurt, then causeExtraKnockback — (attack_knockback + knockback
// enchant)/2 plus 0.5 on a sprint hit — along the attacker's facing
// (skipped only when the total is zero). The composed delta goes to
// chunk trackers as set_entity_motion.
func (s *Server) mobAttackKnockback(sess *Session, eid int32, scale float32) {
	e, ok := s.entities.Get(eid)
	if !ok {
		return
	}
	res := s.mobKnockbackResistance(&e)
	ax, _, az, yaw, _, _ := sess.Pos()
	vx, vy, vz := e.MotionX, e.MotionY, e.MotionZ
	stand := e.Type == mustEntityType("armor_stand")
	if !stand {
		vx, vy, vz = knockDelta(vx, vy, vz, mobHurtKnockbackStrength, res, ax-e.X, az-e.Z, e.Grounded)
	}
	extra := float64(sess.heldStack().enchLevel("knockback")) / 2
	sprint := sprintKnockbackHit(sess, scale)
	if sprint {
		extra += 0.5
	}
	// The stand does not take the primary hurt impulse. Without
	// additional knockback there is no velocity change to send.
	if stand && extra <= 0 {
		return
	}
	if extra > 0 {
		kx, kz := knockbackYaw(yaw)
		vx, vy, vz = knockDelta(vx, vy, vz, extra, res, kx, kz, e.Grounded)
		if sprint {
			s.endSprintKnockback(sess)
		}
	}
	// Vanilla sends nothing here for a non-player victim: the push is
	// the entity's record delta, and ServerEntity.sendChanges publishes
	// it on the next tracker pass - once from the needsSync motion
	// branch and once from the hurt-marked tail, which is the measured
	// two packets a hit produces. Entity.push/addDeltaMovement latch
	// needsSync on the record, so the gate does not depend on the
	// updateInterval phase; an inline broadcast would be a third packet.
	if pe, ok := s.entities.GetPtr(eid); ok {
		pe.MotionX, pe.MotionY, pe.MotionZ = vx, vy, vz
		pe.NeedsSync = true
	}
}

// playerAttackKnockback sends the victim's post-hit velocity as
// set_entity_motion — vanilla restores the server-side delta after
// sending, so only the packet reflects the knockback. The default
// 0.4 push away from the attacker composes with the 0.5 sprint bonus
// along the attacker's facing when the swing was a strong sprint hit.
func (s *Server) playerAttackKnockback(sess, target *Session, scale float32) {
	e, ok := s.entities.GetPtr(target.entityID.Load())
	if !ok || !e.HurtMarked {
		return
	}
	ax, _, az, yaw, _, _ := sess.Pos()
	tx, _, tz, _, _, _ := target.Pos()
	motion, grounded := playerMeleeMotion(target, e)
	res := target.armorKBResist()
	vx, vy, vz := knockDelta(motion[0], motion[1], motion[2], mobHurtKnockbackStrength, res, ax-tx, az-tz, grounded)
	extra := float64(sess.heldStack().enchLevel("knockback")) / 2
	sprint := sprintKnockbackHit(sess, scale)
	if sprint {
		extra += 0.5
	}
	if extra > 0 {
		kx, kz := knockbackYaw(yaw)
		vx, vy, vz = knockDelta(vx, vy, vz, extra, res, kx, kz, grounded)
		if sprint {
			s.endSprintKnockback(sess)
		}
	}
	s.sendPlayerAttackMotion(target, e, motion, [3]float64{vx, vy, vz})
}

func playerMeleeMotion(target *Session, e *Entity) ([3]float64, bool) {
	_, _, _, _, _, grounded := target.Pos()
	if target.travelMotion.entityID == e.ID {
		grounded = e.Grounded
	}
	return [3]float64{e.MotionX, e.MotionY, e.MotionZ}, grounded
}

// A hurt player receives the impulse directly and keeps the original
// travel velocity. A contact without damage only updates the trackers.
func (s *Server) sendPlayerAttackMotion(target *Session, e *Entity, motion, pushed [3]float64) {
	if e.HurtMarked {
		_ = target.write(target.ids().PlaySetEntityMotion, encodeEntityMotion(e.ID, pushed[0], pushed[1], pushed[2]))
		e.HurtMarked = false
	} else {
		motion = pushed
		e.MotionX, e.MotionY, e.MotionZ = pushed[0], pushed[1], pushed[2]
	}
	if motion != [3]float64{e.SentMotionX, e.SentMotionY, e.SentMotionZ} {
		e.SentMotionX, e.SentMotionY, e.SentMotionZ = motion[0], motion[1], motion[2]
		e.SentMotionSet = true
		s.broadcastEntityMotionExcept(e.Dim, e.ID, target, motion[0], motion[1], motion[2])
	}
}

// endSprintKnockback performs vanilla's sprint-hit aftermath: the
// attacker's motion is damped horizontally and sprinting ends, which
// trackers see as a shared-flags entity data update.
func (s *Server) endSprintKnockback(sess *Session) {
	sess.sprinting = false
	s.broadcastSharedFlags(sess)
}

// playerSharedFlags combines the current player state with the last
// effect flags published by the living tick.
func playerSharedFlags(sess *Session) byte {
	flags := sess.effectSharedFlags
	if sess.fireTicks > 0 {
		flags |= 0x01
	}
	if sess.sneaking {
		flags |= 0x02
	}
	if sess.sprinting {
		flags |= 0x08
	}
	if sess.fallFlying {
		flags |= 0x80
	}
	return flags
}

func (s *Server) broadcastSharedFlags(sess *Session) {
	eid := sess.entityID.Load()
	if eid == 0 {
		return
	}
	flags := playerSharedFlags(sess)
	sess.sharedFlags.Store(uint32(flags))
	sess.sharedFlagsDirty = false
	dim := sess.dimName()
	var b protocol.Buffer
	b.VarInt(eid)
	b.Byte(0) // index: shared flags
	b.Byte(0) // type: byte
	b.Byte(flags)
	b.Byte(0xFF)
	body := b.Bytes()
	cache := javaEntityBodyCache{}
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() {
			return true
		}
		if other.dimName() != dim {
			return true
		}
		if !other.tracksEntity(eid) && other.entityID.Load() != eid {
			return true
		}
		_ = cache.writeMetadata(other, mustEntityType("player"), body)
		return true
	})
}

// broadcastEntityMotion sends set_entity_motion to every play-state
// session tracking the entity's dimension.
func (s *Server) broadcastEntityMotion(dim string, eid int32, vx, vy, vz float64) {
	s.broadcastEntityMotionExcept(dim, eid, nil, vx, vy, vz)
}

// broadcastEntityMotionExcept sends motion to the entity's trackers
// and its own session, with an optional recipient exclusion.
func (s *Server) broadcastEntityMotionExcept(dim string, eid int32, except *Session, vx, vy, vz float64) {
	body := encodeEntityMotion(eid, vx, vy, vz)
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other == except || other.state.Load() != StatePlay || !other.spawned.Load() {
			return true
		}
		if other.dimName() != dim {
			return true
		}
		if !other.tracksEntity(eid) && other.entityID.Load() != eid {
			return true
		}
		_ = other.write(other.ids().PlaySetEntityMotion, body)
		return true
	})
}

// encodeEntityMotion builds set_entity_motion: 26.2 ships the delta
// as an LpVec3 (VarInt id + packed low-precision vector).
func encodeEntityMotion(eid int32, vx, vy, vz float64) []byte {
	var b protocol.Buffer
	b.VarInt(eid)
	b.Raw(lpVec3(vx, vy, vz))
	return b.Bytes()
}

// heldIsSword reports whether the main-hand stack is in vanilla's
// SWORDS tag — the gate a sweep attack needs.
func (sess *Session) heldIsSword() bool {
	held := sess.heldStack()
	if held.Empty() {
		return false
	}
	name, ok := itemNameOf(held.ID)
	return ok && strings.HasSuffix(name, "_sword")
}

// particle type ids used by combat feedback (particle registry ids).
const (
	particleDamageIndicator int32 = 14
	particleSweepAttack     int32 = 74
)

// broadcastAttackSound plays one sound_event to every spawned session
// in the attacker's dimension, positioned at the attacker — vanilla's
// playServerSideSound. The holder field is the registry id + 1; the
// coordinates are fixed-point eighths; the seed seeds the client's
// event pitch pick.
func (s *Server) broadcastAttackSound(sess *Session, soundID int32) {
	x, y, z, _, _, _ := sess.Pos()
	var b protocol.Buffer
	b.VarInt(soundID + 1)
	b.VarInt(7) // SoundSource.PLAYERS
	b.Int(int32(x * 8))
	b.Int(int32(y * 8))
	b.Int(int32(z * 8))
	b.Float(1)
	b.Float(1)
	b.Long(0)
	body := b.Bytes()
	dim := sess.dimName()
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != dim {
			return true
		}
		_ = other.write(other.ids().PlaySound, body)
		return true
	})
}

// broadcastParticles sends one level_particles packet (simple particle
// types: the id tail has no per-particle data).
func (s *Server) broadcastParticles(dim string, id int32, x, y, z, xd, yd, zd, speed float64, count int32) {
	var b protocol.Buffer
	b.Byte(0) // overrideLimiter
	b.Byte(0) // alwaysShow
	b.Double(x)
	b.Double(y)
	b.Double(z)
	b.Float(float32(xd))
	b.Float(float32(yd))
	b.Float(float32(zd))
	b.Float(float32(speed))
	b.Int(count)
	b.VarInt(id)
	body := b.Bytes()
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != dim {
			return true
		}
		_ = other.write(other.ids().PlayLevelParticles, body)
		return true
	})
}

// broadcastSpellParticles sends one level_particles packet of the
// entity_effect particle (an INT color tail, measured on both 26.1
// and 26.2; power is not serialized by this particle option).
func (s *Server) broadcastSpellParticles(dim string, color int32, power float32, x, y, z, xd, yd, zd, speed float64, count int32) {
	var b protocol.Buffer
	b.Byte(0) // overrideLimiter
	b.Byte(0) // alwaysShow
	b.Double(x)
	b.Double(y)
	b.Double(z)
	b.Float(float32(xd))
	b.Float(float32(yd))
	b.Float(float32(zd))
	b.Float(float32(speed))
	b.Int(count)
	b.VarInt(28) // entity_effect
	b.Int(color)
	body := b.Bytes()
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != dim {
			return true
		}
		_ = other.write(other.ids().PlayLevelParticles, body)
		return true
	})
}
