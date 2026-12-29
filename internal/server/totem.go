package server

// Totem of undying — LivingEntity.checkTotemDeathProtection parity.
// When a lethal non-bypassing hit lands, a player holding an item
// with the death_protection component (totem_of_undying is the only
// vanilla carrier) survives: the stack shrinks by one, the player
// returns to 1 health, the component's death_effects run (clear all,
// then regen II 45s / absorption II 5s / fire resistance 40s), and
// Entity Event 35 plays the pop animation for every viewer.

import (
	"math"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// mobEffectInst is one active status effect: amplifier is the
// level-1 index (0 = level I), expiry the game tick it ends at.
// hidden is vanilla's hiddenEffect: a lower-amplifier or replaced
// instance that resumes when the stronger one ends; its expiry is
// absolute too, so it keeps decaying while hidden (vanilla ticks
// the hidden instance down alongside the active one).
type mobEffectInst struct {
	amplifier int32
	expiry    int64
	// born is the game clock at creation. Effects are applied mid-tick
	// (commands run off the tick loop), so the instance's first
	// observed tick is the step after its birth — vanilla's instance
	// ticks on the give tick itself with duration=dur, which is why the
	// fire checks below read rem+1 as the effective duration.
	born int64
	// A non-infinite negative duration is visible in the hit's save
	// until the next living tick removes the already spent effect.
	spentDuration int32
	hide          bool
	// flags pins the wire flags byte when nonzero or explicitly set;
	// otherwise derive the byte from hide (mobEffectFlags).
	flags    byte
	flagsSet bool
	hidden   *mobEffectInst
}

// Status-effect state on Session — small fixed map, its own mutex.
// The effect ids are the mob_effect registry protocol ids.
const (
	effectSpeed          = 0
	effectHaste          = 2
	effectMiningFatigue  = 3
	effectInstantHealth  = 5
	effectInstantDamage  = 6
	effectRegeneration   = 9
	effectFireResistance = 11
	effectInvisibility   = 13
	effectAbsorption     = 21
	effectSaturation     = 22
	effectGlowing        = 23
	effectLevitation     = 24
	effectSlowFalling    = 27
	effectConduitPower   = 28
	effectBadOmen        = 30
	effectHeroOfVillage  = 31
	effectRaidOmen       = 34
	effectNautilusBreath = 39
)

// damageTypeBypassesInvulnerability is the vanilla damage-type tag
// contents (data/minecraft/tags/damage_type/bypasses_invulnerability):
// /kill and the void ignore totems.
func damageTypeBypassesInvulnerability(name string) bool {
	return name == "out_of_world" || name == "generic_kill"
}

// tryTotem runs vanilla's checkTotemDeathProtection in the same order:
// main hand then off hand, first stack carrying death protection wins;
// the stack shrinks, the stat and trigger see the pre-shrink item,
// health resets to 1, death effects apply, and event 35 broadcasts.
// mc-go models death_protection as the totem item's default component —
// arbitrary items carrying it via /item components are not yet
// representable.
func (s *Server) tryTotem(sess *Session) bool {
	totemID, _ := world.ItemID("totem_of_undying")
	for _, slot := range []int16{invSlotForHotbar(sess.held.Load()), slotOffhand} {
		st := sess.stackAt(slot)
		if st.Empty() || st.ID != totemID {
			continue
		}
		st.Count--
		if st.Count <= 0 {
			st = ItemStack{}
		}
		sess.setStack(slot, st)
		_ = s.sendContainerSlot(sess, slot, st)
		sess.addItemStat(statUsed, totemID, 1)
		s.fireUsedTotem(sess)
		sess.health = 1
		sess.healthDirty.Store(true)
		s.clearMobEffects(sess)
		s.applyMobEffect(sess, effectRegeneration, 1, 900)
		s.applyMobEffect(sess, effectAbsorption, 1, 100)
		s.applyMobEffect(sess, effectFireResistance, 0, 800)
		s.broadcastEntityEvent(sess.entityID.Load(), 35)
		return true
	}
	return false
}

// applyMobEffect stores an active effect and emits Update Mob Effect
// to the player and everyone tracking them — vanilla's addEffect
// broadcasts to both.
func (s *Server) applyMobEffect(sess *Session, id, amplifier int32, duration int32) {
	s.applyMobEffectFlags(sess, id, amplifier, duration, false)
}

// effectExpiry converts a /effect duration to an absolute game tick;
// negative durations are vanilla's infinite.
func effectExpiry(now int64, ticks int32) int64 {
	if ticks == -1 {
		return -1
	}
	return now + int64(max(ticks, 0))
}

// An infinite duration supersedes a finite one. Equal remaining
// durations do not refresh a visible effect.
func shorterDur(this, other mobEffectInst) bool {
	return this.expiry >= 0 && (other.expiry < 0 || this.expiry < other.expiry)
}

// mobEffectsNBT is the active_effects list of the entity save: each
// instance serializes id, duration (zero omitted; -1 = infinite),
// amplifier (omitted at 0 — a /data get of it replies
// nothing_found on vanilla), ambient/show_particles (default-omitted),
// show_icon, and a nested hidden_effect for a queued instance.
func mobEffectsNBT(effects map[int32]mobEffectInst, now int64) nbt.List {
	if len(effects) == 0 {
		return nbt.List{Elem: nbt.TagEnd}
	}
	items := make([]any, 0, len(effects))
	for id, e := range effects {
		items = append(items, mobEffectNBT(id, e, now))
	}
	return nbt.List{Elem: nbt.TagCompound, Items: items}
}

func mobEffectNBT(id int32, e mobEffectInst, now int64) map[string]any {
	name, _ := MobEffectName(id)
	m := map[string]any{"id": "minecraft:" + name}
	if e.amplifier != 0 {
		m["amplifier"] = int8(e.amplifier)
	}
	dur := int64(-1)
	if e.expiry >= 0 {
		dur = e.expiry - now
	}
	if e.spentDuration < -1 && e.expiry == now {
		dur = int64(e.spentDuration)
	}
	if dur != 0 {
		m["duration"] = int32(dur)
	}
	flags := e.flags
	if flags == 0 && !e.flagsSet {
		flags = mobEffectFlags(e.hide)
	}
	if flags&1 != 0 {
		m["ambient"] = int8(1)
	}
	if flags&2 == 0 {
		m["show_particles"] = int8(0)
	}
	m["show_icon"] = int8(0)
	if flags&4 != 0 {
		m["show_icon"] = int8(1)
	}
	if e.hidden != nil {
		hidden := mobEffectNBT(id, *e.hidden, now)
		delete(hidden, "id")
		m["hidden_effect"] = hidden
	}
	return m
}

// stashHiddenEffect stores a weaker-but-longer instance under the
// active one's hiddenEffect — MobEffectInstance.update's else arm.
func (s *Server) stashHiddenEffect(sess *Session, id int32, inst mobEffectInst) {
	sess.effMu.Lock()
	defer sess.effMu.Unlock()
	e, ok := sess.effects[id]
	if !ok {
		return
	}
	if e.hidden == nil {
		e.hidden = &inst
	} else {
		e.hidden.mergeHidden(inst)
	}
	sess.effects[id] = e
}

// mergeHidden applies MobEffectInstance.update to a hidden chain
// node: stronger replaces (pushing this under it when shorter),
// same-amplifier-longer extends, weaker-longer recurses deeper.
func (e *mobEffectInst) mergeHidden(other mobEffectInst) {
	switch {
	case other.amplifier > e.amplifier:
		keep := e.hidden
		if shorterDur(other, *e) {
			prev := *e
			other.hidden = &prev
			*e = other
			return
		}
		*e = other
		e.hidden = keep
	case other.amplifier == e.amplifier && shorterDur(*e, other):
		e.expiry = other.expiry
	case other.amplifier != e.amplifier && shorterDur(*e, other):
		if e.hidden == nil {
			e.hidden = &other
		} else {
			e.hidden.mergeHidden(other)
		}
	}
}

// applyMobEffectFlags is applyMobEffect with the /effect hideParticles
// flag: hiding clears particles and icon from the fresh-effect mask 0x0E.
// A duration < 0 is vanilla's infinite and never expires.
func (s *Server) applyMobEffectFlags(sess *Session, id, amplifier int32, duration int32, hideParticles bool) {
	s.applyMobEffectWire(sess, id, amplifier, duration, hideParticles, mobEffectFlags(hideParticles))
}

// applyMobEffectWire is applyMobEffectFlags with the packet's flags
// byte pinned — vanilla constructs some instances with flag
// combinations the hide-derived mask can't express (raid-victory hero
// status is icon-only: ambient=false, visible=false, showIcon=true).
func (s *Server) applyMobEffectWire(sess *Session, id, amplifier int32, duration int32, hideParticles bool, flags byte) {
	sess.effMu.Lock()
	if sess.effects == nil {
		sess.effects = map[int32]mobEffectInst{}
	}
	expiry := effectExpiry(sess.effectNow(), duration)
	inst := mobEffectInst{amplifier: amplifier, expiry: expiry, born: sess.effectNow(), hide: hideParticles, flags: flags, flagsSet: true}
	if duration < -1 {
		inst.spentDuration = duration
	}
	if prev, ok := sess.effects[id]; ok {
		inst.flags &^= 8 // onEffectUpdated does not request a fresh blend.
		switch {
		case prev.amplifier < amplifier:
			// A shorter, stronger effect suspends the previous one.
			if shorterDur(inst, prev) {
				inst.hidden = &prev
			}
		case prev.amplifier == amplifier:
			// Same-amplifier update: the duration is replaced outright
			// (the gate already ensured the new one is longer) and the
			// hidden chain carries over untouched.
			inst.hidden = prev.hidden
		}
	}
	sess.effects[id] = inst
	sess.refreshEffectParticles = true
	sess.effMu.Unlock()
	s.setPlayerEffectAttributes(sess, id, inst)
	if id == effectLevitation {
		x, y, z, _, _, _ := sess.Pos()
		sess.levitationStart = []float64{x, y, z}
		sess.levitationStartTick = s.clock.count
	}
	// Vanilla's onEffectAdded raises the absorb pool to the effect's
	// ceiling — 4 half-hearts per level — but never lowers it.
	if id == effectAbsorption {
		pool := float32(4 * (amplifier + 1))
		if pool > sess.absorb {
			sess.absorb = pool
		}
	}
	// Stored instantaneous instances apply through their living ticks.
	// Direct potion doses use applyInstantEffectScaled separately.
	s.sendMobEffectUpdate(sess, id, inst)
	s.fireEffectsChanged(sess)
}

// applyInstantEffect is MobEffectInstance.onEffectStarted's
// instantenous arm (HealOrHarmMobEffect): instant_health heals
// 4<<amplifier, instant_damage hurts 6<<amplifier as magic. Java's
// ishl masks the shift to 5 bits (amplifier&31) — Go's << does not,
// so the mask is explicit: amp 200 lands on 4<<8=1024 like vanilla.
func (s *Server) applyInstantEffect(sess *Session, id, amplifier int32, src ...damageSource) {
	s.applyInstantEffectScaled(sess, id, amplifier, 1, src...)
}

func (s *Server) applyInstantEffectScaled(sess *Session, id, amplifier int32, scale float64, src ...damageSource) {
	srcs := damageSource{typeName: "magic"}
	if len(src) > 0 {
		srcs = src[0]
	}
	switch id {
	case effectSaturation:
		// Direct Saturation delivery is one FoodData dose; unlike health
		// and harm it ignores the potion's proximity/dose scale.
		sess.applySaturationDose(amplifier)
	case effectInstantHealth:
		if !sess.dead {
			amount := max(int32(math.Floor(float64(float64(int32(4)<<(amplifier&31))*scale)+0.5)), 0)
			sess.healPlayer(float32(amount))
		}
	case effectInstantDamage:
		amount := max(int32(math.Floor(float64(float64(int32(6)<<(amplifier&31))*scale)+0.5)), 0)
		msg := translatable("death.attack.magic", literal(sess.getName()))
		if srcs.cause != 0 {
			if ce, ok := s.entities.Get(srcs.cause); ok {
				if cn, nok := EntityTypeName(ce.Type); nok {
					msg = translatable("death.attack.indirectMagic", literal(sess.getName()), translatable("entity.minecraft."+cn))
				}
			}
		}
		s.damageWith(sess, float32(amount), msg, srcs)
	}
}

// playerGiveEffect runs the player half of LivingEntity.addEffect for
// /effect give. True reports that the update gate accepted the instance.
// Storing or declining an instance adds no instantaneous dose; an active
// instance delivers its effect on the next eligible living tick.
func (s *Server) playerGiveEffect(t *Session, id, amplifier, ticks int32, hideParticles bool, src ...damageSource) bool {
	return s.playerGiveEffectFlags(t, id, amplifier, ticks, hideParticles, nil, src...)
}
func (s *Server) playerGiveEffectFlags(t *Session, id, amplifier, ticks int32, hideParticles bool, flags *byte, src ...damageSource) bool {
	now := t.effectNow()
	if e, live := sessEffect(t, id, now); live {
		newInst := mobEffectInst{amplifier: amplifier, expiry: effectExpiry(now, ticks), born: now}
		switch {
		case amplifier > e.amplifier:
			// fall through and apply
		case amplifier == e.amplifier && shorterDur(e, newInst):
			// duration update — apply
		case amplifier < e.amplifier && shorterDur(e, newInst):
			s.stashHiddenEffect(t, id, newInst)
			if flags == nil {
				return s.potionPlayerFlags(t, id, amplifier, ticks, mobEffectFlags(hideParticles), false)
			}
			return false
		default:
			// A declined store adds no instantaneous dose. The existing
			// active instance retains its own living-tick schedule.
			if flags == nil {
				return s.potionPlayerFlags(t, id, amplifier, ticks, mobEffectFlags(hideParticles), false)
			}
			return false
		}
	}
	if flags == nil {
		s.applyMobEffectFlags(t, id, amplifier, ticks, hideParticles)
	} else {
		s.applyMobEffectWire(t, id, amplifier, ticks, hideParticles, *flags)
	}
	return true
}

// mobEffectImmunity is LivingEntity.canBeAffected's per-type veto
// set — addEffect refuses these effect ids for the type outright.
// Measured on 26.2: WitherSkeleton.canBeAffected returns false for
// WITHER.
var mobEffectImmunity = map[string][]string{
	"wither_skeleton": {"wither"},
}

// mobGiveEffect is the world-entity arm of LivingEntity.addEffect: the
// canBeAffected veto, then the same update() gate on e.Effects,
// update_mob_effect out to trackers, and the instant arm routed
// through the mob heal/hurt helpers.
func (s *Server) mobGiveEffect(e *Entity, id, amplifier, ticks int32, hideParticles bool, src ...*damageInfo) bool {
	return s.mobGiveEffectFlags(e, id, amplifier, ticks, mobEffectFlags(hideParticles), src...)
}

func (s *Server) mobGiveEffectFlags(e *Entity, id, amplifier, ticks int32, flags byte, src ...*damageInfo) bool {
	if kn, _ := EntityTypeName(e.Type); kn != "" {
		for _, ename := range mobEffectImmunity[kn] {
			if eid, ok := MobEffectID(ename); ok && eid == id {
				return false
			}
		}
	}
	now := s.clock.count
	newInst := mobEffectInst{amplifier: amplifier, expiry: effectExpiry(now, ticks), born: now, hide: flags&2 == 0, flags: flags, flagsSet: true}
	if ticks < -1 {
		newInst.spentDuration = ticks
	}
	if e.Effects == nil {
		e.Effects = map[int32]mobEffectInst{}
	}
	if prev, ok := e.Effects[id]; ok && (prev.expiry < 0 || prev.expiry > now) {
		switch {
		case amplifier > prev.amplifier:
			if shorterDur(newInst, prev) {
				prevCopy := prev
				newInst.hidden = &prevCopy
			}
		case amplifier == prev.amplifier && shorterDur(prev, newInst):
			newInst.hidden = prev.hidden
		case amplifier < prev.amplifier && shorterDur(prev, newInst):
			prev.mergeHidden(newInst)
			changed := potionMergeFlags(&prev, flags, false, amplifier, ticks, now)
			e.Effects[id] = prev
			e.MetaDirty = e.MetaDirty || changed
			if changed {
				e.refreshParticles = true
				s.sendMobEffectToRiders(e, id, prev, false)
			}
			return changed
		default:
			changed := potionMergeFlags(&prev, flags, false, amplifier, ticks, now)
			e.Effects[id] = prev
			e.MetaDirty = e.MetaDirty || changed
			if changed {
				e.refreshParticles = true
				s.sendMobEffectToRiders(e, id, prev, false)
			}
			return changed
		}
	}
	e.Effects[id] = newInst
	e.refreshParticles = true
	setNPCMovementEffectAttribute(e, id, newInst)
	// LivingEntity.onEffectAdded sends update_mob_effect to passengers
	// only; trackers see the effect through entity data (particles) and
	// the attribute-modifier resend on the next sendChanges.
	e.MetaDirty = true
	e.AttrDirty = true
	s.sendMobEffectToRiders(e, id, newInst, false)
	return true
}

// mobInstantEffect is HealOrHarmMobEffect.applyInstantenousEffect for
// world entities: heal 4<<amplifier / magic-hurt 6<<amplifier, with the
// inverted_healing_and_harm tag flipping the arm for undead mobs
// (isHarm == isInverted picks heal). Java's ishl masks the shift to 5
// bits; Go's << needs it explicit — amp 200 lands on <<8 like vanilla.
func (s *Server) mobInstantEffect(e *Entity, id, amplifier int32, src ...*damageInfo) {
	s.mobInstantEffectScaled(e, id, amplifier, 1, src...)
}

func (s *Server) mobInstantEffectScaled(e *Entity, id, amplifier int32, scale float64, src ...*damageInfo) {
	if id != effectInstantHealth && id != effectInstantDamage {
		return
	}
	info := &damageInfo{typeName: "magic"}
	if len(src) > 0 && src[0] != nil {
		info = src[0]
	}
	d := &dataEntity{mob: e}
	inverted := d.entityInTag("inverted_healing_and_harm")
	if (id == effectInstantDamage) == inverted {
		amount := int32(math.Floor(float64(float64(int32(4)<<(amplifier&31))*scale) + 0.5))
		if amount > 0 {
			s.entities.Heal(e.ID, float32(amount))
		}
		return
	}
	if amount := int32(math.Floor(float64(float64(int32(6)<<(amplifier&31))*scale) + 0.5)); amount > 0 {
		s.damageMob(e, float32(amount), info.typeName, nil, info)
	}
}

// mobLiveEffectCount / mobHasLiveEffect mirror the session side's
// "expired-but-unflushed counts as gone" rule for world entities.
func mobLiveEffectCount(e *Entity, now int64) int {
	n := 0
	for _, inst := range e.Effects {
		if inst.expiry < 0 || inst.expiry > now {
			n++
		}
	}
	return n
}

func mobHasLiveEffect(e *Entity, id int32, now int64) bool {
	inst, ok := e.Effects[id]
	return ok && (inst.expiry < 0 || inst.expiry > now)
}

// mobClearAllEffects is LivingEntity.removeAllEffects for world
// entities. Riders receive direct removals. Other trackers receive the
// resulting metadata and attributes on the next entity update.
func (s *Server) mobClearAllEffects(e *Entity) {
	for id, inst := range e.Effects {
		removeNPCMovementEffectAttribute(e, id)
		s.sendMobEffectToRiders(e, id, inst, true)
	}
	e.Effects = nil
	e.MetaDirty = true
	e.AttrDirty = true
}

// mobClearEffect removes one live instance the same way.
func (s *Server) mobClearEffect(e *Entity, id int32) {
	if inst, present := e.Effects[id]; present {
		removeNPCMovementEffectAttribute(e, id)
		s.sendMobEffectToRiders(e, id, inst, true)
	}
	delete(e.Effects, id)
	e.MetaDirty = true
	e.AttrDirty = true
}

// clearMobEffects is vanilla's ClearAllStatusEffectsConsumeEffect: each
// active effect leaves with a Remove Mob Effect packet.
func (s *Server) clearMobEffects(sess *Session) {
	sess.effMu.Lock()
	ids := make([]int32, 0, len(sess.effects))
	for id := range sess.effects {
		ids = append(ids, id)
	}
	sess.effects = nil
	sess.effMu.Unlock()
	for _, id := range ids {
		s.finishRemovedMobEffect(sess, id)
	}
}

// removeMobEffect drops one effect and emits Remove Mob Effect.
func (s *Server) removeMobEffect(sess *Session, id int32) {
	sess.effMu.Lock()
	_, present := sess.effects[id]
	delete(sess.effects, id)
	sess.effMu.Unlock()
	if present {
		s.finishRemovedMobEffect(sess, id)
	}
}

// The caller has already removed a known active instance (expiry/clear/raid),
// or removeMobEffect captured that transition. Absent-effect requests do not
// remove unrelated command modifiers or emit effect-removal callbacks.
func (s *Server) finishRemovedMobEffect(sess *Session, id int32) {
	if id == effectAbsorption {
		sess.absorb = 0
	}
	if id == effectLevitation {
		sess.levitationStart = nil
	}
	s.removePlayerEffectAttributes(sess, id)
	body := mobEffectRemoveBody(sess.entityID.Load(), id)
	_ = sess.writeMobEffect776(body, true)
	s.broadcastMobEffect776(sess.dimName(), sess, body, true)
	s.fireEffectsChanged(sess)
}

// broadcastToDim writes body to every play-state session in dim except
// `except` — the entity's owner gets the direct write, trackers the
// fanout (vanilla's broadcastToPlayerAndTrackers shape).
func (s *Server) broadcastToDim(dim string, except *Session, id int32, body []byte) {
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other == except || other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != dim {
			return true
		}
		_ = other.write(id, body)
		return true
	})
}

func mobEffectFlags(hideParticles bool) byte {
	flags := byte(0x0E) // particles + icon + blend — vanilla's applied-effect flags
	if hideParticles {
		flags &^= 0x06
	}
	return flags
}

// sendMobEffectUpdate emits one Update Mob Effect for the live
// instance of id — used on give and on the hidden-effect downgrade.
func (s *Server) sendMobEffectUpdate(sess *Session, id int32, e mobEffectInst) {
	s.sendMobEffectUpdateFlags(sess, id, e.amplifier, e.wireRemaining(sess.effectNow()), e.wireFlags())
}

func (e mobEffectInst) wireFlags() byte {
	flags := e.flags
	if flags == 0 && !e.flagsSet {
		flags = mobEffectFlags(e.hide)
	}
	return flags
}

func (e mobEffectInst) wireRemaining(now int64) int32 {
	if e.spentDuration < -1 && now == e.expiry {
		return e.spentDuration
	}
	if e.expiry < 0 {
		return -1
	}
	return int32(e.expiry - now)
}

// mobEffectTickStep expires active effects on the game clock and emits
// Remove Mob Effect, matching vanilla's LivingEntity.tickEffects. When
// the expiring instance carries a hiddenEffect the slot downgrades to
// it instead of clearing (MobEffectInstance.downgradeToHiddenEffect),
// which surfaces as an Update Mob Effect with the lower amplifier.
func (s *Server) playerEffectTickStep() {
	m := s.sessions.snapshot()
	if m == nil {
		return
	}
	for _, entry := range m.entries {
		sess := entry.player
		if !sess.gameplayTickReady() {
			continue
		}
		// Per-tick applyEffectTick hooks run before the expiry sweep —
		// MobEffectInstance.tick applies the effect while it still has
		// duration, so a conversion at remaining>0 preempts removal.
		sess.effMu.Lock()
		if len(sess.effects) == 0 {
			age := s.playerEffectEntityAge(sess)
			sess.infiniteEffectAge, sess.infiniteEffectAgeSet = age, true
			if len(sess.effectDisplay.particles) != 0 || sess.effectDisplay.ambient || sess.effectDisplay.refresh || sess.refreshEffectParticles {
				sess.effectDisplay = playerEffectDisplay{}
				sess.refreshEffectParticles = false
			}
			sess.effMu.Unlock()
			var flags byte
			if sess.mode() == GameModeSpectator {
				flags = 0x20
			}
			if sess.effectSharedFlags != flags {
				sess.effectSharedFlags = flags
				sess.queueSharedFlags()
			}
			continue
		}
		badOmen, hasBadOmen := sess.effects[effectBadOmen]
		raidOmen, hasRaidOmen := sess.effects[effectRaidOmen]
		raidOmenDue := hasRaidOmen && raidOmen.expiry >= 0 && raidOmen.expiry-sess.effectNow() == 1
		if hasBadOmen {
			sess.effMu.Unlock()
			s.badOmenTick(sess, badOmen)
			sess.effMu.Lock()
		}
		// Periodic applyEffectTick hooks on the session arm —
		// MobEffect.shouldApplyEffectTickThisTick rates: poison fires
		// every 25>>amplifier remaining ticks (magic 1.0 while
		// health>1), wither every 40>>amplifier, regeneration every
		// 50>>amplifier (heal 1.0 below max), hunger every tick
		// (0.005*(amplifier+1) exhaustion, player-only).
		entityTick := s.consumeInfinitePlayerTick(sess)
		var activeBuf [8]mobEffectInst
		var idBuf [8]int32
		active := activeBuf[:0]
		ids := idBuf[:0]
		now := sess.effectNow()
		for id, inst := range sess.effects {
			remaining := inst.expiry - now
			// The deferred final finite argument is 1 at expiry. It needs
			// an actual entity tick, just like the infinite argument path.
			if (inst.expiry < 0 && entityTick) || (inst.expiry >= 0 && (remaining > 0 || (remaining == 0 && entityTick))) {
				ids = append(ids, id)
				active = append(active, inst)
			}
		}
		runRaidOmen := raidOmenDue && sess.raidOmenPos != nil
		if len(ids) > 0 || runRaidOmen {
			sess.effMu.Unlock()
			for i, id := range ids {
				s.applyEffectTickSession(sess, id, active[i])
			}
			if runRaidOmen && sess.raidOmenPos != nil {
				// RaidOmenMobEffect fires exactly once, on the last live
				// tick of the 600-tick instance.
				pos := *sess.raidOmenPos
				sess.raidOmenPos = nil
				s.createOrExtendRaid(sess, sess.dimension(), pos)
			}
			sess.effMu.Lock()
			now = sess.effectNow()
		}
		var expired, downgraded []int32
		for id, e := range sess.effects {
			if e.expiry >= 0 && now >= e.expiry {
				if e.hidden != nil {
					resumed := *e.hidden
					resumed.flags = potionStoredFlags(resumed) &^ 8
					resumed.flagsSet = true
					sess.effects[id] = resumed
					downgraded = append(downgraded, id)
					continue
				}
				expired = append(expired, id)
				delete(sess.effects, id)
			}
		}
		var flags byte
		if _, glowing := sess.effects[effectGlowing]; glowing {
			flags |= 0x40
		}
		if _, invisible := sess.effects[effectInvisibility]; invisible || sess.mode() == GameModeSpectator {
			flags |= 0x20
		}
		particles := effectParticleList(sess.effects, now)
		sess.effectDisplay = playerEffectDisplay{
			particles: particles,
			ambient:   effectsAmbient(sess.effects),
			refresh:   len(particles) > 0 && (sess.refreshEffectParticles || sess.effectDisplay.refresh || len(downgraded) > 0),
		}
		sess.refreshEffectParticles = false
		sess.effMu.Unlock()
		for _, id := range expired {
			s.finishRemovedMobEffect(sess, id)
		}
		for _, id := range downgraded {
			e, live := sessEffect(sess, id, sess.effectNow())
			if live {
				s.setPlayerEffectAttributes(sess, id, e)
				s.sendMobEffectUpdate(sess, id, e)
				s.fireEffectsChanged(sess)
			}
		}
		if sess.effectSharedFlags != flags {
			sess.effectSharedFlags = flags
			sess.queueSharedFlags()
		}
	}
}

func (s *Server) mobEffectTickStep() {
	if !s.clock.isFrozen() {
		s.playerEffectTickStep()
	}
	// World-entity expiry and downgrades send effect packets to riders.
	// Other trackers receive the resulting metadata and attributes.
	// applyEffectTick hooks run first — the same periodic rates as
	// the session arm (poison 25, wither 40, regen 50 >>amplifier).
	// Java player bodies store their effects on Session.effects above, so
	// only non-Java-player entities (m.unbound) can carry world-entity effects.
	s.entities.mu.RLock()
	hasUnbound := len(s.entities.unbound) != 0
	s.entities.mu.RUnlock()
	if !hasUnbound {
		return
	}
	cloudType, cloudOK := EntityTypeID("area_effect_cloud")
	affected := s.entities.unboundTickMembers(func(e *Entity) bool {
		// A cloud carries a dose. Only active effects tick here.
		return !e.awaitingColumn && !e.Dying && len(e.Effects) != 0 && (!cloudOK || e.Type != cloudType)
	})
	for _, e := range affected {
		ep, ok := s.entities.GetPtr(e.ID)
		if !ok {
			continue
		}
		s.tickMobEffects(ep, false)
	}
}

// While the world is frozen, a player can still give a whole riding
// graph a living tick. Move its local effect deadlines back one step,
// including hidden durations. Keep infinity distinct from an already
// spent zero at game time zero.
func (s *Server) frozenMountedEffects(e *Entity) {
	e.TickCount++
	e.beginLivingTick()
	if len(e.Effects) == 0 {
		return
	}
	for id, inst := range e.Effects {
		for p := &inst; p != nil; p = p.hidden {
			if p.expiry == 0 {
				continue
			}
			if p.expiry > 0 {
				p.expiry--
			}
			p.born--
		}
		e.Effects[id] = inst
	}
	s.tickMobEffects(e, true)
}

// A shot can apply its effect after the target's tick but before
// this sweep. A frozen mount instead gets a new living tick with
// the world clock stopped, even at world time zero.
func (s *Server) tickMobEffects(ep *Entity, mounted bool) {
	entityTick := s.consumeInfiniteMobTick(ep)
	for id, inst := range ep.Effects {
		remaining := inst.expiry - s.clock.count
		if (inst.expiry < 0 && !entityTick) || (inst.expiry >= 0 && (remaining < 0 || (remaining == 0 && !entityTick))) {
			continue
		}
		s.applyEffectTickEntity(ep, id, inst)
	}
	changed := false
	for id, inst := range ep.Effects {
		// A freshly created body has not had a living tick yet. Keep
		// even a zero-duration instance until its first tick can
		// remove it; it must not produce an effect pulse.
		if inst.expiry >= 0 && s.clock.count >= inst.expiry && (mounted || s.clock.count > inst.born) {
			if inst.hidden != nil {
				ep.Effects[id] = *inst.hidden
				ep.refreshParticles = true
				setNPCMovementEffectAttribute(ep, id, *inst.hidden)
				s.sendMobEffectToRiders(ep, id, *inst.hidden, false)
			} else {
				removeNPCMovementEffectAttribute(ep, id)
				delete(ep.Effects, id)
				s.sendMobEffectToRiders(ep, id, inst, true)
			}
			changed = true
		}
	}
	if changed {
		ep.MetaDirty = true
		ep.AttrDirty = true
	}
}

// applyEffectTickSession fires one periodic hook for a live status
// effect instance on a player session — the session arm of
// MobEffectInstance.tick's applyEffectTick dispatch.
func (s *Server) applyEffectTickSession(sess *Session, id int32, inst mobEffectInst) {
	rem := inst.expiry - sess.effectNow()
	if (inst.expiry >= 0 && rem < 0) || sess.dead || sess.effectNow() <= inst.born {
		return
	}
	duration := effectTickArgument(inst, sess.effectNow(), s.playerEffectEntityAge(sess))
	switch id {
	case effectInstantHealth, effectInstantDamage:
		if duration >= 1 && sess.health > 0 {
			s.applyInstantEffect(sess, id, inst.amplifier)
		}
	case 19: // wither: hurt 1.0 wither() every 40>>amplifier
		if effectPeriodicTickDue(40, inst.amplifier, duration) {
			s.damageWith(sess, 1.0, translatable("death.attack.wither", literal(sess.getName())),
				damageSource{typeName: "wither"})
		}
	case 18: // poison: hurt 1.0 magic() every 25>>amplifier, never below 1 hp
		if effectPeriodicTickDue(25, inst.amplifier, duration) && sess.health > 1 {
			s.damageWith(sess, 1.0, translatable("death.attack.magic", literal(sess.getName())),
				damageSource{typeName: "magic"})
		}
	case 9: // regeneration: heal 1.0 every 50>>amplifier below max
		if effectPeriodicTickDue(50, inst.amplifier, duration) && sess.health < sess.server.playerMaxHealth(&sess.playerRecord) {
			sess.healPlayer(1)
		}
	case 16: // hunger: causeFoodExhaustion every tick, players only
		if m := sess.mode(); m == GameModeSurvival || m == GameModeAdventure {
			sess.addExhaustion(0.005 * float32(inst.amplifier+1))
		}
	case effectSaturation: // saturation: FoodData.eat(amplifier+1, 1.0) every tick
		if duration < 1 {
			return
		}
		sess.applySaturationDose(inst.amplifier)
	}
}

// applyEffectTickEntity fires the same periodic hooks on a world
// entity — hunger has no mob arm (players only).
func (s *Server) applyEffectTickEntity(ep *Entity, id int32, inst mobEffectInst) {
	rem := inst.expiry - s.clock.count
	if (inst.expiry >= 0 && rem < 0) || s.clock.count <= inst.born {
		return
	}
	duration := effectTickArgument(inst, s.clock.count, int64(ep.TickCount))
	switch id {
	case effectInstantHealth, effectInstantDamage:
		if duration >= 1 && ep.Health > 0 {
			s.mobInstantEffect(ep, id, inst.amplifier)
		}
	case 19:
		if effectPeriodicTickDue(40, inst.amplifier, duration) {
			s.damageMob(ep, 1.0, "wither", nil, &damageInfo{typeName: "wither"})
		}
	case 18:
		if effectPeriodicTickDue(25, inst.amplifier, duration) && ep.Health > 1 {
			s.damageMob(ep, 1.0, "magic", nil, &damageInfo{typeName: "magic"})
		}
	case 9:
		if effectPeriodicTickDue(50, inst.amplifier, duration) {
			s.entities.Heal(ep.ID, 1.0)
		}
	}
}

// badOmenTick is BadOmenMobEffect.applyEffectTick — runs every tick the
// effect is live: a non-spectator on non-peaceful difficulty inside a
// village converts Bad Omen into a 600-tick Raid Omen at the same
// amplifier and records the position the raid will anchor to. The one
// skip is a raid at that position already at max omen level. The
// return-false in vanilla removes Bad Omen the same tick.
func (s *Server) badOmenTick(sess *Session, inst mobEffectInst) {
	if sess.gameMode == 3 || int32(s.difficulty) == 0 {
		return
	}
	x, y, z, _, _, _ := sess.Pos()
	d := sess.dimension()
	pos := world.Pos{X: int(math.Floor(x)), Y: int(math.Floor(y)), Z: int(math.Floor(z))}
	if !d.raidIsVillage(pos) {
		return
	}
	if ex := d.raidAt(pos.X, pos.Y, pos.Z); ex != nil && ex.omen >= raidOmenMax {
		return
	}
	s.applyMobEffectFlags(sess, effectRaidOmen, inst.amplifier, 600, false)
	// The measured native stream sometimes includes this same-tick
	// no-blend refresh after the fresh Raid Omen update; its cause is
	// not yet established.
	s.sendMobEffectUpdateFlags(sess, effectRaidOmen, inst.amplifier, 600, 0x06)
	sess.raidOmenPos = &pos
	s.removeMobEffect(sess, effectBadOmen)
}

// sendMobEffectUpdateFlags emits one Update Mob Effect with the flags
// byte spelled out — ServerPlayer.onEffectUpdated always sends the
// no-blend form, which is what the extra raid-omen frame is.
func (s *Server) sendMobEffectUpdateFlags(sess *Session, id, amplifier, duration int32, flags byte) {
	body := mobEffectUpdateBody(sess.entityID.Load(), id, amplifier, duration, flags)
	_ = sess.writeMobEffect776(body, false)
	s.broadcastMobEffect776(sess.dimName(), sess, body, false)
}

func mobEffectUpdateBody(entity, id, amplifier, duration int32, flags byte) []byte {
	var b protocol.Buffer
	b.VarInt(entity)
	b.VarInt(id)
	b.VarInt(amplifier)
	b.VarInt(duration)
	b.Byte(flags)
	return b.Bytes()
}

func mobEffectRemoveBody(entity, id int32) []byte {
	var b protocol.Buffer
	b.VarInt(entity)
	b.VarInt(id)
	return b.Bytes()
}

func (s *Server) writeVehicleEffect(sess *Session, vehicle *Entity, id int32, effect mobEffectInst, remove bool) {
	if remove {
		_ = sess.writeMobEffect776(mobEffectRemoveBody(vehicle.ID, id), true)
		return
	}
	body := mobEffectUpdateBody(vehicle.ID, id, effect.amplifier, effect.wireRemaining(s.clock.count), effect.wireFlags()&^0x08)
	_ = sess.writeMobEffect776(body, false)
}

func (s *Server) sendMobEffectToRiders(vehicle *Entity, id int32, effect mobEffectInst, remove bool) {
	for _, rider := range vehicle.Passengers {
		sess := s.sessionByEntityID(rider)
		if sess != nil && sess.ver.Protocol == ProtocolVersion && sess.riding.Load() == vehicle.ID && sess.state.Load() == StatePlay {
			s.writeVehicleEffect(sess, vehicle, id, effect, remove)
		}
	}
}

func (s *Server) clearRiddenMobEffects(sess *Session, vehicle *Entity) {
	if sess.ver.Protocol != ProtocolVersion || !vehicle.Living || sess.state.Load() != StatePlay {
		return
	}
	for id := range vehicle.Effects {
		_ = sess.writeMobEffect776(mobEffectRemoveBody(vehicle.ID, id), true)
	}
}

// A 776 client receives another player's effect packets only while riding
// that player. Its updates do not carry the owner's blend flag.
func (s *Server) broadcastMobEffect776(dim string, except *Session, body []byte, remove bool) {
	cache := javaEntityBodyCache{}
	riderBody := body
	if !remove {
		riderBody = append([]byte(nil), body...)
		riderBody[len(riderBody)-1] &^= 0x08
	}
	vehicle := except.entityID.Load()
	s.sessions.Range(func(_, value any) bool {
		other := value.(*Session)
		if other == except || other.state.Load() != StatePlay || !other.spawned.Load() || other.dimName() != dim {
			return true
		}
		if other.ver.Protocol != ProtocolVersion {
			_ = cache.writeMobEffect(other, body, remove)
		} else if vehicle != 0 && other.riding.Load() == vehicle {
			_ = cache.writeMobEffect(other, riderBody, remove)
		}
		return true
	})
}

// mobEffectsFromNBT restores scalar instances plus recursively encoded Details.
// A hidden Details record inherits its parent's effect ID; it has no id field.
func mobEffectsFromNBT(value any, now int64) map[int32]mobEffectInst {
	list, ok := value.(nbt.List)
	if !ok {
		return nil
	}
	out := map[int32]mobEffectInst{}
	for _, entry := range list.Items {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name, ok := m["id"].(string)
		if !ok {
			continue
		}
		id, ok := MobEffectID(strings.TrimPrefix(name, "minecraft:"))
		if !ok {
			continue
		}
		if inst, ok := mobEffectDetailsFromNBT(m, now, 0); ok {
			out[id] = inst
		}
	}
	return out
}
func mobEffectDetailsFromNBT(m map[string]any, now int64, depth int) (mobEffectInst, bool) {
	if depth > 16 {
		return mobEffectInst{}, false
	}
	duration := nbtNumberOr(m["duration"], 0)
	expiry := now + int64(max(duration, 0))
	if duration == -1 {
		expiry = -1
	}
	flags := byte(8)
	if potionBool(m, "ambient", false) {
		flags |= 1
	}
	visible := potionBool(m, "show_particles", true)
	if visible {
		flags |= 2
	}
	if potionBool(m, "show_icon", visible) {
		flags |= 4
	}
	inst := mobEffectInst{amplifier: potionAmplifier(m["amplifier"]), expiry: expiry, born: now, hide: !visible, flags: flags, flagsSet: true}
	if duration < -1 {
		inst.spentDuration = duration
	}
	if raw, ok := m["hidden_effect"]; ok {
		child, ok := raw.(map[string]any)
		if !ok {
			return mobEffectInst{}, false
		}
		hidden, ok := mobEffectDetailsFromNBT(child, now, depth+1)
		if !ok {
			return mobEffectInst{}, false
		}
		inst.hidden = &hidden
	}
	return inst, true
}
