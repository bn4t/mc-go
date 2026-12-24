package server

import (
	"errors"
	"strconv"
	"strings"

	"math"
	"math/rand"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// cooldownReady reports whether the item's use_cooldown group is free —
// vanilla's ItemStack.use gates on player.getCooldowns().isOnCooldown
// before the item even dispatches, so a hot cooldown fails silently.
func (sess *Session) cooldownReady(group string) bool {
	group = normalizeID(group)
	sess.cdMu.Lock()
	defer sess.cdMu.Unlock()
	for _, current := range sess.cooldowns {
		if current.group == group && current.remaining > 0 {
			return false
		}
	}
	return true
}

type itemCooldown struct {
	group     string
	remaining int32
}

// addCooldown is ServerPlayerItemCooldowns.addCooldown: the group is
// use_cooldown's cooldownGroup (or the item id), the wire packet is
// ClientboundCooldownPacket {Identifier, VarInt ticks}.
func (s *Server) addCooldown(sess *Session, group string, ticks int32) {
	group = normalizeID(group)
	sess.cdMu.Lock()
	for i, current := range sess.cooldowns {
		if current.group == group {
			sess.cooldowns[i].remaining = ticks
			sess.cdMu.Unlock()
			sess.sendCooldown(group, ticks)
			return
		}
	}
	sess.cooldowns = append(sess.cooldowns, itemCooldown{group, ticks})
	sess.cdMu.Unlock()
	sess.sendCooldown(group, ticks)
}

func (sess *Session) sendCooldown(group string, ticks int32) {
	var b protocol.Buffer
	b.String(group)
	b.VarInt(ticks)
	_ = sess.write(sess.ids().PlayCooldown, b.Bytes())
}

// The use frame is the first frame of the countdown. Groups expire in
// the player pass, even while world time stands still. Remove them before
// publishing the zero so a follow-up use can be accepted immediately.
func (sess *Session) tickCooldowns() {
	sess.cdMu.Lock()
	var expired []string
	kept := sess.cooldowns[:0]
	for _, current := range sess.cooldowns {
		current.remaining--
		if current.remaining <= 0 {
			expired = append(expired, current.group)
		} else {
			kept = append(kept, current)
		}
	}
	clear(sess.cooldowns[len(kept):])
	sess.cooldowns = kept
	sess.cdMu.Unlock()
	for _, group := range expired {
		sess.sendCooldown(group, 0)
	}
}

// goatHornSoundIDs maps the instrument name to its sound_event
// registry id — every goat-horn instrument shares range 256.0 and
// use_duration 7.0 (140 ticks of cooldown).
var goatHornSoundIDs = map[string]int32{
	"ponder_goat_horn": 841, "sing_goat_horn": 842, "seek_goat_horn": 843,
	"feel_goat_horn": 844, "admire_goat_horn": 845, "call_goat_horn": 846,
	"yearn_goat_horn": 847, "dream_goat_horn": 848,
}

// useGoatHorn is InstrumentItem.use: a stack whose instrument
// component resolves plays it — startUsingItem, the entity-anchored
// horn sound at volume range/16 (RECORDS source, the tooter excepted),
// the 140-tick cooldown, and CONSUME. A stack with the component
// removed is vanilla's FAIL no-op.
func (s *Server) useGoatHorn(sess *Session, st ItemStack, hand int32) {
	if st.InstrumentRemoved {
		return
	}
	inst := st.Instrument
	if inst == "" {
		inst = "ponder_goat_horn" // goat_horn's default component
	}
	snd, ok := goatHornSoundIDs[inst]
	if !ok {
		return
	}
	if !s.startHeldUse(sess, hand, st.ID) {
		return
	}
	sess.hornUseRemaining = 140
	// Level.playSound(player, player, event, RECORDS, range/16, 1):
	// entity-anchored to the tooter, broadcast at 16*16=256 blocks,
	// the tooter excluded (the client plays it locally).
	s.playSoundEntity(sess.dimName(), sess.entityID.Load(), snd, 2, 16.0, 1.0, sess)
	s.addCooldown(sess, st.cooldownGroup("goat_horn"), sess.hornUseRemaining)
	sess.addItemStat(statUsed, st.ID, 1)
}

// The instrument timer runs independently of its cooldown. A completed
// use applies the stack's component before the old timer can expire.
// An interrupted use leaves the instrument cooldown running.
func (s *Server) tickHorn(sess *Session) {
	if sess.hornUseRemaining == 0 {
		return
	}
	sess.hornUseRemaining--
	if sess.hornUseRemaining != 0 {
		return
	}
	st, _ := sess.stackForHand(sess.useHand())
	_ = s.sendEntityEvent(sess, sess.entityID.Load(), 9)
	s.applyUseCooldown(sess, st, "goat_horn")
	s.stopHeldUse(sess)
}

// handleUseItem processes Use Item: food begins eating; everything else
// is acknowledged by coverage only for now. Like a use on a block it is
// dropped until the client reports its terrain loaded.
func (s *Server) handleUseItemPacket(sess *Session, p protocol.Packet) {
	const packetType = "ServerboundUseItemPacket"
	r := protocol.NewPacketReader(p.Data)
	hand, err := r.VarInt()
	if err != nil {
		s.checkDecodedPlayBody(sess, p, packetType, err, r.Remaining())
		return
	}
	if s.rejectInvalidItemHand(sess, hand, "use_item") {
		return
	}
	seq, seqErr := r.VarInt()
	yaw, yawErr := r.Float()
	pitch, pitchErr := r.Float()
	if !s.checkDecodedPlayBody(sess, p, packetType, errors.Join(seqErr, yawErr, pitchErr), r.Remaining()) {
		return
	}
	if !sess.interactionsOpen(s.TickCount()) || sess.dead || (sess.ver.Protocol == ProtocolVersion && seq < 0) {
		return
	}
	// ackBlockChangesUpTo runs unconditionally at the top of vanilla's
	// handler, before the item dispatch.
	s.sendBlockAck(sess, seq)
	// A shield raises instead of eating/drawing; the raised flag lives
	// until the release_use_item action. Vanilla reads the hand the
	// packet asked for — an offhand use ignores the main hand stack.
	st, heldSlot := sess.stackForHand(hand)
	// A different item can own the timer, even if this stack has
	// no cooldown component of its own.
	if un, ok := world.ItemName(st.ID); ok && !st.Empty() && !sess.cooldownReady(st.cooldownGroup(un)) {
		return
	}
	if isBundle(st) {
		s.startBundleUse(sess, hand, st)
		return
	}
	if un, ok := itemNameOf(st.ID); ok && !st.Empty() {
		if _, bucket := bucketContents[un]; bucket || mobBucketEntity[un] != "" {
			s.useBucket(sess, hand, yaw, pitch, un)
			return
		}
		if strings.HasSuffix(un, "_spawn_egg") {
			s.useSpawnEggAir(sess, hand, yaw, pitch, strings.TrimSuffix(un, "_spawn_egg"))
			return
		}
		if strings.HasSuffix(un, "_spear") {
			s.spearStart(sess, hand, st.ID, un)
			return
		}
		if un == "ender_eye" {
			s.throwEnderEye(sess, hand, yaw, pitch)
			return
		}
		if un == "glass_bottle" {
			s.useGlassBottle(sess, hand, yaw, pitch)
			return
		}
		if dispenseBoatEntity[un] != "" {
			s.useBoatItem(sess, hand, yaw, pitch, un)
			return
		}
	}
	if un, ok := itemNameOf(st.ID); ok && !st.Empty() && un == "shield" {
		sess.shieldOffhand = hand == 1
		sess.blocking.Store(true)
		return
	}
	if un, ok := itemNameOf(st.ID); ok && !st.Empty() && strings.HasSuffix(un, "_on_a_stick") {
		s.useFoodOnAStick(sess, hand)
		return
	}
	// Both book types can open a written component. Successful resolution
	// sends its contents before opening. A size refusal refreshes on the player pass.
	if un, ok := itemNameOf(st.ID); ok && !st.Empty() && (un == "written_book" || un == "writable_book") && st.BookWritten != "" {
		resolved, sendNow := s.resolveWrittenBook(sess, st)
		if resolved.BookWritten != st.BookWritten {
			sess.setStack(heldSlot, resolved)
			if sendNow {
				s.sendHeldBookSlot(sess, heldSlot, resolved)
			} else {
				if sess.pendingBookSlots == nil {
					sess.pendingBookSlots = make(map[int16]ItemStack)
				}
				sess.pendingBookSlots[heldSlot] = resolved
			}
		}
		var b protocol.Buffer
		b.VarInt(hand)
		sess.write(IDPlayOpenBook, b.Bytes())
		return
	}
	// EggItem/SnowballItem/ExperienceBottleItem/EnderPearlItem.use and
	// WindChargeItem.use: instant throws, not hold-uses. The pearl and
	// charge carry use_cooldown — an in-flight group is a silent FAIL.
	if un, ok := itemNameOf(st.ID); ok && !st.Empty() {
		switch un {
		case "egg", "blue_egg", "brown_egg", "snowball", "experience_bottle", "ender_pearl", "wind_charge", "splash_potion", "lingering_potion":
			s.throwHandItem(sess, hand, st, un, yaw, pitch)
			return
		case "goat_horn":
			s.useGoatHorn(sess, st, hand)
			return
		case "firework_rocket":
			// FireworkRocketItem.use acts only while the sender is
			// fall-flying — a grounded use is vanilla's PASS no-op.
			if sess.fallFlying {
				s.useFireworkBoost(sess, st, hand)
			}
			return
		}
	}
	// EmptyMapItem.use: consume one empty map, mint a filled_map
	// keyed to a fresh scale-0 data entry, and play the take_result
	// sound at the player.
	if un, ok := itemNameOf(st.ID); ok && !st.Empty() && un == "map" {
		_, handSlot := sess.stackForHand(hand)
		s.useEmptyMap(sess, st, handSlot)
		return
	}
	held := sess.heldStack()
	if held.Empty() {
		return
	}
	name, ok := itemNameOf(held.ID)
	if !ok {
		return
	}
	if name == "fishing_rod" {
		// FishingRodItem.use is not a hold-use: each use either casts
		// a new bobber or retrieves the live one. Vanilla casts from
		// the use packet's own rotation floats.
		s.useFishingRod(sess, yaw, pitch)
		return
	}
	if name == "bow" {
		// Vanilla bows draw on use even in creative (which skips the
		// arrow check until release); the shot lands on release.
		sess.bowStartTick = s.TickCount()
		return
	}
	if strings.HasSuffix(name, "_spear") {
		// A use of the other hand cannot start the main-hand spear.
		return
	}
	if name == "trident" {
		// TridentItem.use starts the same hold; releaseUsing needs
		// >= 10 ticks before the trident actually leaves the hand.
		sess.tridentStartTick = s.TickCount()
		return
	}
	if name == "crossbow" {
		s.useCrossbow(sess)
		return
	}
	if name == "spyglass" {
		// Spyglasses scope while held — vanilla keeps the item "in
		// use" until release or deselect and fires using_item every
		// tick in between.
		sess.usingItemID = held.ID
		sess.usingItemOffhand = false
		return
	}
	f, ok := foodTable[name]
	if !ok {
		return
	}
	// Consumable.canConsume: the hunger check only runs when the stack
	// carries a FOOD component — consumable-only items (milk, potions,
	// ominous bottle) are always consumable regardless of hunger.
	if !f.foodless && !f.always && sess.food >= defaultFood {
		return
	}
	sess.eatingTicks = f.eatTicks
	sess.eatingItem = held.ID
}

// A different hotbar slot ends the old main-hand action without releasing a
// charged item. Offhand hold actions remain active across the selection.
func (s *Server) cancelMainHandUse(sess *Session) {
	if sess.bowStartTick != 0 || sess.tridentStartTick != 0 || sess.crossbowStartTick != 0 || sess.eatingTicks > 0 {
		x, y, z, _, _, _ := sess.Pos()
		s.emitGameEvent(sess.dimension(), "item_interact_finish", x, y, z, sess, "")
	}
	sess.bowStartTick, sess.tridentStartTick, sess.crossbowStartTick = 0, 0, 0
	sess.eatingTicks, sess.eatingItem = 0, 0
	if !sess.shieldOffhand {
		sess.blocking.Store(false)
	}
	if sess.useFlags&useActive == 0 && !sess.usingItemOffhand {
		sess.usingItemID = 0
	}
}

// eatTickStep advances eating; finishing restores hunger and consumes
// the item.
func (s *Server) eatTickStep() {
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if !sess.gameplayTickReady() || sess.eatingTicks <= 0 {
			return true
		}
		held := sess.heldStack()
		if held.Empty() || held.ID != sess.eatingItem {
			sess.eatingTicks = 0
			return true
		}
		sess.eatingTicks--
		if sess.eatingTicks > 0 {
			return true
		}
		name, ok := itemNameOf(held.ID)
		if !ok {
			return true
		}
		f, ok := foodTable[name]
		if !ok {
			return true
		}
		s.finishConsume(sess, held, name, f)
		return true
	})
}

// addFood updates the food pools and queues their ordinary vitals receipt.
func (sess *Session) addFood(nutrition int32, saturation float32) {
	sess.food = min(sess.food+nutrition, defaultFood)
	sess.saturation = min(sess.saturation+saturation, float32(sess.food))
	sess.healthDirty.Store(true)
}

// finishConsume is ItemStack.finishUsingItem: Consumable.onConsume runs
// stat+trigger, the stack's ConsumableListeners (food hunger, potion
// contents, stew effects, ominous amplifier), then the consumable's
// own effect list; consume(1) shrinks the stack; afterwards
// applyAfterUseComponentSideEffects handles use_remainder and
// use_cooldown.
func (s *Server) finishConsume(sess *Session, held ItemStack, name string, f foodConsume) {
	slot := invSlotForHotbar(sess.held.Load())
	sess.addItemStat(statUsed, held.ID, 1)
	s.fireConsumeItem(sess, name)

	// FoodProperties.onConsume: hunger/saturation plus the PLAYER_BURP
	// broadcast (PLAYERS 0.5, pitch uniform 0.9-1.0).
	sess.addFood(int32(f.nutrition), float32(f.nutrition)*float32(f.satMod)*2)
	x, y, z, _, _, _ := sess.Pos()
	s.playSoundSrc(sess.dimName(), x, y, z, 1310, 7, 0.5, 0.9+rand.Float32()*0.1, nil) // entity.player.burp
	// LivingEntity.stopUsingItem's finishUsingItem posts EAT or DRINK
	// at the eater's feet — foodConsume.drink splits them.
	if f.drink {
		s.emitGameEvent(sess.dimension(), "drink", x, y, z, sess, "")
	} else {
		s.emitGameEvent(sess.dimension(), "eat", x, y, z, sess, "")
	}

	// PotionContents.onConsume → applyToLivingEntity: the potion's
	// MobEffectInstance list with the default 1.0 duration scale.
	if held.Potion != "" || held.PotionExtra != "" {
		for _, eff := range potionStackEffects(held) {
			id, ok := MobEffectID(eff.name)
			if !ok {
				continue
			}
			if isInstantaneousEffect(id) {
				s.applyInstantEffectScaled(sess, id, eff.amp, 1, damageSource{typeName: "indirect_magic", cause: sess.entityID.Load(), direct: sess.entityID.Load()})
				continue
			}
			dur := scaledPotionTicks(eff.dur, potionDurationScale(held))
			if eff.custom {
				applied := s.playerGiveEffectFlags(sess, id, eff.amp, dur, eff.flags&2 == 0, &eff.flags)
				s.potionPlayerFlags(sess, id, eff.amp, dur, eff.flags, applied)
			} else {
				s.playerGiveEffect(sess, id, eff.amp, dur, false)
			}
		}
	}
	// SuspiciousStewEffects.onConsume: each entry applies with its own
	// stored duration (the "name:dur" pairs the component codec wrote).
	if held.StewEffects != "" {
		for _, part := range strings.Split(held.StewEffects, ",") {
			kv := strings.SplitN(part, ":", 2)
			if len(kv) != 2 {
				continue
			}
			dur, _ := strconv.Atoi(kv[1])
			if id, ok := MobEffectID(kv[0]); ok {
				s.applyMobEffect(sess, id, 0, int32(dur))
			}
		}
	}
	// OminousBottleAmplifier.onConsume: BAD_OMEN 6000s at the stack's
	// amplifier, ambient=false, visible=false, icon=true — the same
	// 0x04 flags byte the hero-of-the-village grant uses.
	if held.BottleAmpSet && name == "ominous_bottle" {
		if id, ok := MobEffectID("bad_omen"); ok {
			s.applyMobEffectWire(sess, id, held.BottleAmp, 120000, false, 0x04)
		}
	}

	// The consumable's own onConsume effects, in list order.
	if f.clear {
		s.removeAllMobEffects(sess)
	}
	for _, n := range f.remove {
		if id, ok := MobEffectID(n); ok {
			s.removeMobEffect(sess, id)
		}
	}
	for _, e := range f.effects {
		// ApplyStatusEffectsConsumeEffect: ONE shared rand roll decides
		// whether the whole effect list applies.
		if e.prob < 1 && rand.Float64() >= e.prob {
			continue
		}
		if id, ok := MobEffectID(e.effect); ok {
			s.applyMobEffect(sess, id, int32(e.amplifier), scaledPotionTicks(int32(e.duration), potionDurationScale(held)))
		}
	}
	if f.teleport {
		s.chorusTeleport(sess)
	}

	// stack.consume(1, entity): shrinks unless the eater has infinite
	// materials (creative/spectator).
	creative := sess.mode() == GameModeCreative || sess.mode() == GameModeSpectator
	preCount := held.Count
	if !creative {
		sess.consumeHeld(1)
	}

	// applyAfterUseComponentSideEffects: use_remainder converts, then
	// use_cooldown. Infinite-material players get neither.
	if f.converts != "" && !creative {
		if rid, ok := world.ItemID(f.converts); ok {
			rem := ItemStack{ID: rid, Count: 1}
			// convertIntoRemainder: an emptied slot swaps in the
			// remainder; a still-full one adds the remainder to the
			// inventory, spilling to a drop when full.
			sess.invMu.Lock()
			cur := sess.inv[slot]
			sess.invMu.Unlock()
			if cur.Empty() || cur.Count <= 0 {
				sess.invMu.Lock()
				sess.inv[slot] = rem
				sess.invMu.Unlock()
				_ = s.sendContainerSlot(sess, slot, rem)
			} else {
				left, _ := sess.addStack(rem)
				_ = s.sendContainerContent(sess)
				if !left.Empty() {
					s.dropItemLocked(sess, left)
				}
			}
		}
		_ = preCount
	}
	s.applyUseCooldown(sess, held, name)
}

// chorusTeleport is TeleportRandomlyConsumeEffect.apply +
// LivingEntity.randomTeleport: up to 16 tries at
// (x+(rand-0.5)*16, clamp(y+(rand-0.5)*16, minY, minY+height-1),
// z+(rand-0.5)*16), walking down to the first solid support. A
// landing succeeds when the player's box is free of solids and
// liquids; on success the particles event (46), the chorus sound at
// the NEW position, and a fall-distance reset.
func (s *Server) chorusTeleport(sess *Session) {
	d := sess.dimension()
	if d == nil {
		return
	}
	x, y, z, _, _, _ := sess.Pos()
	for i := 0; i < 16; i++ {
		dx := x + (rand.Float64()-0.5)*16
		dy := math.Max(float64(d.minY), math.Min(float64(d.minY+d.height-1), y+(rand.Float64()-0.5)*16))
		dz := z + (rand.Float64()-0.5)*16
		bx, bz := int(math.Floor(dx)), int(math.Floor(dz))
		by := int(math.Floor(dy))
		for by > d.minY {
			below := d.w.GetBlock(world.Pos{X: bx, Y: by - 1, Z: bz})
			if !world.NonSolid(below) {
				break
			}
			by--
		}
		if by <= d.minY {
			continue
		}
		if !s.playerAABBClear(d, dx, float64(by), dz) {
			continue
		}
		s.teleportWithin(sess, dx, float64(by), dz)
		// TeleportRandomlyConsumeEffect's endermanTeleport posts
		// TELEPORT at the landing spot.
		s.emitGameEvent(d, "teleport", dx, float64(by), dz, sess, "")
		s.broadcastEntityEvent(sess.entityID.Load(), 46) // teleport particles
		// ChorusFruitItem's sound: PLAYERS 1.0/1.0 at the NEW pos.
		s.playSoundSrc(sess.dimName(), dx, float64(by), dz, 373, 7, 1.0, 1.0, nil)
		sess.fallDistance = 0
		return
	}
}

// playerAABBClear is the randomTeleport landing check: the 0.6×1.8
// player box must overlap no solid cell and contain no liquid.
func (s *Server) playerAABBClear(d *dimension, x, y, z float64) bool {
	const half = 0.3
	for bx := int(math.Floor(x - half)); float64(bx) < x+half; bx++ {
		for by := int(math.Floor(y)); float64(by) < y+1.8; by++ {
			for bz := int(math.Floor(z - half)); float64(bz) < z+half; bz++ {
				b := d.w.GetBlock(world.Pos{X: bx, Y: by, Z: bz})
				if _, _, isFluid := fluidOf(b); isFluid {
					return false
				}
				if !world.NonSolid(b) && !moveNoCollision(b) {
					return false
				}
			}
		}
	}
	return true
}

// removeAllMobEffects is LivingEntity.removeAllEffects: every active
// effect goes with its Remove Mob Effect broadcast.
func (s *Server) removeAllMobEffects(sess *Session) {
	sess.effMu.Lock()
	ids := make([]int32, 0, len(sess.effects))
	for id := range sess.effects {
		ids = append(ids, id)
	}
	sess.effMu.Unlock()
	for _, id := range ids {
		s.removeMobEffect(sess, id)
	}
}
