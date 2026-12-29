package server

import (
	"math"
	"math/rand"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

// Equines use their own feeding path. The other foods are item tags
// from the active version, including the nested meat entries for wolves.
var animalFood = func() map[string]map[string]bool {
	foods := map[string]map[string]bool{
		"horse":  {"wheat": true, "apple": true, "golden_carrot": true, "golden_apple": true, "hay_block": true},
		"donkey": {"wheat": true, "apple": true, "golden_carrot": true, "golden_apple": true, "hay_block": true},
		"llama":  {"wheat": true, "hay_block": true},
	}
	for _, kind := range []string{"armadillo", "axolotl", "bee", "cat", "chicken", "cow", "fox", "frog", "goat", "hoglin", "ocelot", "panda", "pig", "rabbit", "sheep", "sniffer", "strider", "turtle", "wolf"} {
		foods[kind] = map[string]bool{}
		for _, item := range data.ItemTags[kind+"_food"] {
			foods[kind][item] = true
		}
	}
	foods["mooshroom"] = foods["cow"]
	return foods
}()

// Record the same identity that will go into the native entity tag.
func (s *Server) beginAnimalLove(e *Entity, feeder *Session) {
	e.InLove = 600
	e.loveCause = feeder.getUUID()
	e.hasLoveCause = true
	s.broadcastEntityEventTo(nil, e.Dim, e.ID, 18)
}

func (s *Server) loveFeeder(e *Entity) *Session {
	if !e.hasLoveCause {
		return nil
	}
	return s.sessionByUUID(e.loveCause)
}

// Animal.mobInteract gives food to a growing baby or an adult ready
// to breed. A handled interaction cannot also mount, tame or toggle
// sitting on that click.
func (s *Server) feedAnimal(sess *Session, eid int32, hand int32) bool {
	e, ok := s.entities.GetPtr(eid)
	if !ok || !e.Living || e.Dying || sess.mode() == GameModeSpectator {
		return false
	}
	name, _ := EntityTypeName(e.Type)
	if isEquineName(name) || name == "cat" && !e.tamed {
		return false
	}
	held, slot := sess.stackForHand(hand)
	food, ok := itemNameOf(held.ID)
	if held.Empty() || !ok {
		return false
	}
	if name == "happy_ghast" {
		if !e.Baby || !itemTagHas("happy_ghast_food", food) {
			return false
		}
	} else if !animalFood[name][food] {
		return false
	}
	// Bee.mobInteract handles flowers with a direct effect before
	// the normal age, growth lock and breeding checks.
	if name == "bee" {
		var effect string
		var duration int32
		switch food {
		case "open_eyeblossom":
			effect, duration = "poison", 25
		case "wither_rose":
			effect, duration = "wither", 40
		}
		if effect != "" {
			if sess.mode() != GameModeCreative {
				sess.consumeSlot(slot, 1)
			}
			id, _ := MobEffectID(effect)
			s.mobGiveEffect(e, id, 0, duration, false)
			s.firePlayerInteractedEntity(sess, name, food)
			return true
		}
	}
	if e.Baby {
		if e.AgeLocked {
			return false
		}
	} else if e.Age != 0 || e.InLove > 0 || name == "turtle" && e.HasEgg {
		return false
	}
	creative := sess.mode() == GameModeCreative
	if name == "axolotl" {
		bucket, _ := world.ItemID("water_bucket")
		s.createFilledResult(sess, slot, ItemStack{ID: bucket, Count: 1}, true)
	} else if !creative {
		sess.consumeSlot(slot, 1)
	}
	if e.Baby {
		gain := feedingAgeGain(-e.Age)
		e.Age += gain
		e.ForcedAge += gain
	} else {
		s.beginAnimalLove(e, sess)
	}
	if name == "hoglin" {
		e.PersistenceRequired = true
	}
	s.animalEatingSounds(e, name, creative || held.Count > 1)
	s.firePlayerInteractedEntity(sess, name, food)
	if !e.Baby || name == "panda" {
		s.swingAfterEntityInteraction(sess, hand)
	}
	return true
}

// AgeableMob.getSpeedUpSecondsWhenFeeding rounds down twice.
// Both the remaining time and the ten percent gain round down to
// whole seconds. Even a zero gain still consumes the food.
func feedingAgeGain(remaining int32) int32 {
	return int32(float32(remaining/20)*0.1) * 20
}

func (s *Server) animalEatingSounds(e *Entity, name string, foodRemains bool) {
	switch name {
	case "goat", "sniffer":
		sound := int32(1553)
		if name == "goat" {
			sound = 737
			if e.Goat.Screaming {
				sound = 746
			}
		}
		// The second goat voice depends on the stack after feeding.
		n := 1
		if name == "sniffer" || foodRemains {
			n++
		}
		for range n {
			s.playSoundEntity(e.Dim, e.ID, sound, 6, 1, 0.8+float32(rand.Float32()*(float32(1.2)-0.8)), nil)
		}
	case "frog":
		s.playSoundEntity(e.Dim, e.ID, 682, 6, 2, 1, nil)
	case "armadillo":
		s.mobPositionedSound(e, 54, 6, 1, voicePitchE(e))
	case "pig":
		if sound, ok := variantVoice(e, name, "eat_sound"); ok {
			s.mobPositionedSound(e, sound, 6, 1, voicePitchE(e))
		}
	case "fox":
		s.mobPositionedSound(e, 652, 6, 1, 1)
	case "strider":
		s.mobPositionedSound(e, 1544, 6, 1, voicePitch())
	}
}

// equineMates is the breedable equines' canMate matrix: horses and
// donkeys cross (the baby is always a mule), llamas mate anywhere in
// the llama family, camels with camels. Mules, skeleton and zombie
// horses report canMate false — they never enter this table.
var equineMates = map[string]map[string]bool{
	"horse":        {"horse": true, "donkey": true},
	"donkey":       {"horse": true, "donkey": true},
	"llama":        {"llama": true, "trader_llama": true},
	"trader_llama": {"llama": true, "trader_llama": true},
	"camel":        {"camel": true},
}

// equineCanParent is AbstractHorse.canParent: not a vehicle, not a
// passenger, tamed (Camel.isTamed reports true always), adult, and at
// full health. The isInLove half rides the caller's InLove gate.
func equineCanParent(e *Entity) bool {
	name, _ := EntityTypeName(e.Type)
	if len(e.Passengers) > 0 || e.Riding != 0 || e.Baby {
		return false
	}
	if !e.Tamed && name != "camel" && name != "camel_husk" {
		return false
	}
	return e.Health >= e.MaxHealth
}

// equineOffspringType resolves getBreedOffspring's type: horse×donkey
// either way makes a mule, makeNewLlama clones the caller's llama
// type, everything else copies its own.
func equineOffspringType(name, mateName string) string {
	switch name {
	case "horse":
		if mateName == "donkey" {
			return "mule"
		}
		return "horse"
	case "donkey":
		if mateName == "horse" {
			return "mule"
		}
		return "donkey"
	case "trader_llama":
		return "trader_llama"
	default:
		return name
	}
}

// equineOffspringAttr is createOffspringAttribute: both parents'
// bases clamp to the attribute's roll range, the baby's value is the
// midpoint plus a triangle-quality roll over the parents' spread
// padded by 15% of the range — then folded back at the bounds.
func equineOffspringAttr(pa, pb, lo, hi float64) float64 {
	pa = max(lo, min(hi, pa))
	pb = max(lo, min(hi, pb))
	margin := float64(0.15 * (hi - lo))
	span := math.Abs(pa-pb) + margin*2.0
	avg := (pa + pb) / 2.0
	quality := (rand.Float64()+rand.Float64()+rand.Float64())/3.0 - 0.5
	v := avg + float64(span*quality)
	if v > hi {
		return hi - (v - hi)
	}
	if v < lo {
		return lo + (lo - v)
	}
	return v
}

// equineParentAttr is getAttributeBaseValue: the /attribute override
// wins, then the per-type supplier.
func equineParentAttr(e *Entity, attr string) float64 {
	if v, ok := e.AttrBase[attr]; ok {
		return v
	}
	if name, ok := EntityTypeName(e.Type); ok {
		if v, ok := mobAttrBases[name][attr]; ok {
			return v
		}
	}
	return 0
}

// equineBreedOffspring applies getBreedOffspring's per-type rolls to
// the fresh baby: the horse/llama families get the three-attribute
// blend (max_health 15-30, jump_strength 0.4-1.0, movement_speed
// 0.1125-0.3375 — the generate* zero/one-bounds), the horse rolls
// its skin/marking mix, the llama its strength and variant.
func equineBreedOffspring(e, mate, baby *Entity, name, mateName string) {
	// Camel.getBreedOffspring never calls setOffspringAttributes —
	// camel babies keep supplier bases, so the camel family returns
	// before the blend (and has no variant/strength rolls below).
	if name == "camel" || name == "camel_husk" {
		return
	}
	baby.AttrBase = map[string]float64{}
	for _, a := range []struct {
		attr   string
		lo, hi float64
	}{
		{"max_health", 15, 30},
		{"jump_strength", 0.4, 1.0},
		{"movement_speed", 0.1125, 0.3375},
	} {
		baby.AttrBase[a.attr] = equineOffspringAttr(
			equineParentAttr(e, a.attr), equineParentAttr(mate, a.attr), a.lo, a.hi)
		baby.markAttrTouched(a.attr)
	}
	// max_health's setBaseValue clamps the current health down to the
	// new max — the baby spawned at the 53 supplier default takes the
	// blended value as its live health.
	if mh := float32(baby.AttrBase["max_health"]); baby.Health > mh {
		baby.Health = mh
	}
	baby.MaxHealth = float32(baby.AttrBase["max_health"])
	switch name {
	case "horse", "donkey":
		if babyName, _ := EntityTypeName(baby.Type); babyName == "horse" {
			// Horse.getBreedOffspring: selectSkin = nextInt(9)
			// (<4 self, <8 partner, else random variant), then
			// selectMarking = nextInt(5) (<2 self, <4 partner, else
			// random marking) — packed low|high bytes.
			skin := int(e.Variant & 0xFF)
			switch r := rand.Intn(9); {
			case r < 4:
			case r < 8:
				skin = int(mate.Variant & 0xFF)
			default:
				skin = rand.Intn(7)
			}
			mark := int((e.Variant >> 8) & 0xFF)
			switch r := rand.Intn(5); {
			case r < 2:
			case r < 4:
				mark = int((mate.Variant >> 8) & 0xFF)
			default:
				mark = rand.Intn(5)
			}
			baby.Variant = int32(skin | mark<<8)
			baby.MetaDirty = true
		}
	case "llama", "trader_llama":
		// Llama.getBreedOffspring: strength = nextInt(max
		// parent's)+1, bumped once more on a 3% roll (setStrength
		// clamps [1,5]); variant picks a parent at a coin flip.
		maxS := max(e.Strength, mate.Strength)
		baby.Strength = 1 + rand.Int31n(maxS)
		if rand.Float32() < 0.03 {
			baby.Strength++
		}
		if baby.Strength > 5 {
			baby.Strength = 5
		}
		if rand.Float32() < 0.5 {
			baby.LlamaVariant = e.LlamaVariant
		} else {
			baby.LlamaVariant = mate.LlamaVariant
		}
		baby.MetaDirty = true
		if babyName, _ := EntityTypeName(baby.Type); babyName == "trader_llama" {
			baby.PersistenceRequired = true
		}
	}
}

// breedPair is Animal.spawnChildFromBreeding: love clears on both
// parents and they take the 6000-tick (5-minute) cooldown, a baby of
// their species spawns at the breeder, 1-7 xp drops at the pair, and
// the last feeder earns bred_animals criteria.
func (s *Server) breedPair(e, mate *Entity, name string) {
	causer, partnerCauser := s.loveFeeder(e), s.loveFeeder(mate)
	e.InLove, mate.InLove = 0, 0
	e.Age, mate.Age = 6000, 6000
	e.BreedTime, mate.BreedTime = 0, 0
	mateName, _ := EntityTypeName(mate.Type)
	babyName := name
	if _, eq := equineMates[name]; eq {
		babyName = equineOffspringType(name, mateName)
	}
	babyType, ok := EntityTypeID(babyName)
	if !ok {
		babyType = e.Type
	}
	baby := s.entities.Spawn(&Entity{
		Type:      babyType,
		Dim:       e.Dim,
		X:         e.X,
		Y:         e.Y,
		Z:         e.Z,
		Living:    true,
		Health:    float32(mobAttrBases[babyName]["max_health"]),
		MaxHealth: float32(mobAttrBases[babyName]["max_health"]),
		Age:       -24000,
		Baby:      true,
	})
	if _, eq := equineMates[name]; eq {
		equineBreedOffspring(e, mate, baby, name, mateName)
	}
	if name == "goat" {
		baby.Goat = goatKidTraits(e.Goat, mate.Goat, rand.Intn(2) == 0, rand.Float64())
	}
	if name == "fox" {
		// FoxBreedGoal.breed(): the offspring trusts the love
		// causes — the animal's feeder first (slot0), then the
		// partner's when it is a different player (addTrustedEntity
		// fills slot0 then slot1, two max). EntityReference.of is
		// the feeder's uuid.
		for _, feeder := range []*Session{causer, partnerCauser} {
			if feeder == nil {
				continue
			}
			u := feeder.getUUID()
			dup := false
			for _, ex := range baby.FoxTrusted {
				if ex == u {
					dup = true
					break
				}
			}
			if !dup {
				baby.FoxTrusted = append(baby.FoxTrusted, u)
			}
		}
	}
	s.broadcastEntitySpawn(nil, *baby)
	s.broadcastEntityMetadata(baby.ID, encodeLivingMetadata(baby, nil))
	// finalizeSpawnChildFromBreeding broadcasts event 18 on `this` —
	// the hearts land on the parent, never on the baby.
	s.broadcastEntityEventTo(nil, e.Dim, e.ID, 18)
	// ExperienceOrb.award: one orb worth 1-7.
	s.spawnXPOrb(e.Dim, e.X, e.Y, e.Z, int32(1+rand.Intn(7)))
	if causer == nil {
		causer = partnerCauser
	}
	if causer != nil {
		s.fireBredAnimal(causer, name)
	}
}

// sessionByName finds the play-state session with that name.
func (s *Server) sessionByName(name string) *Session {
	var out *Session
	s.sessions.Range(func(_, v any) bool {
		p := v.(*Session)
		if p.getName() == name {
			out = p
			return false
		}
		return true
	})
	return out
}

// tameFood maps tameable species to the item that tames them and the
// 1-in-N success odds vanilla rolls per use: wolves take bones (NOT
// their breed food — tamed wolves breed on meat), cats and ocelots raw
// fish, parrots any seed.
var tameFood = map[string]struct {
	items map[string]bool
	odds  int
}{
	"wolf":   {map[string]bool{"bone": true}, 3},
	"cat":    {map[string]bool{"cod": true, "salmon": true}, 3},
	"ocelot": {map[string]bool{"cod": true, "salmon": true}, 3},
	"parrot": {map[string]bool{
		"wheat_seeds": true, "melon_seeds": true, "pumpkin_seeds": true,
		"beetroot_seeds": true, "torchflower_seeds": true,
	}, 10},
}

// tameAnimal handles Interact/Interact-At on a tameable mob holding its
// taming item: one item is consumed (in survival), the vanilla odds
// roll decides, and the outcome broadcasts entity status 7 (hearts) or
// 6 (smoke). A tame fires tame_animal.
func (s *Server) tameAnimal(sess *Session, eid int32, hand int32) bool {
	s.entities.mu.RLock()
	e, ok := s.entities.byID[eid]
	s.entities.mu.RUnlock()
	if !ok || !e.Living || e.tamed {
		return false
	}
	name, ok := EntityTypeName(e.Type)
	if !ok {
		return false
	}
	tf, ok := tameFood[name]
	if !ok {
		return false
	}
	// Wolf's untamed arm gates on !isAngry — an angry wolf's bone
	// click falls to Animal.mobInteract (not food) and never rolls.
	if e.AngryAt != ([16]byte{}) {
		return false
	}
	held, hslot := sess.stackForHand(hand)
	if held.Empty() {
		return false
	}
	iname, ok := itemNameOf(held.ID)
	if !ok || !tf.items[iname] {
		return false
	}
	if sess.mode() == GameModeSurvival || sess.mode() == GameModeAdventure {
		sess.consumeSlot(hslot, 1)
	}
	if rand.Intn(tf.odds) != 0 {
		s.broadcastEntityEventTo(nil, e.Dim, e.ID, 6) // tame failed — smoke
		// The consume already happened — SUCCESS_SERVER: the sit
		// toggle arm never runs on this click.
		return true
	}
	e.tamed = true
	e.owner = sess.getName()
	e.ownerUUID = sess.uuid
	// Wolf.mobInteract and Cat.mobInteract's tryToTame both end in
	// setOrderedToSit(true) — a plain field in 26.2: the tame packs
	// flags 0x04 alone; the 0x01 pose bit lands a tick later via
	// SitWhenOrderedToGoal (only with AI). Parrot's roll stands too.
	if name == "wolf" || name == "cat" {
		e.Sitting = true
	}
	// Taming requests exactly 40 health even when a modifier
	// increases the effective maximum beyond 40.
	if name == "wolf" {
		e.setTamableHealthBase(40)
		e.Health = min(float32(40), e.MaxHealth)
	}
	e.MetaDirty = true
	s.broadcastEntityEventTo(nil, e.Dim, e.ID, 7) // tamed — hearts
	s.broadcastEntityAnimation(sess, sess.entityID.Load(), 0)
	s.fireTamedAnimal(sess, name)
	return true
}

// tamableCollarDye is the collar-repaint arm Wolf.mobInteract and
// Cat.mobInteract run inside isTame, ordered before the sit toggle:
// owner + <color>_dye + color!=collar → setCollarColor + consume(1).
// The fallthroughs differ per species and the caller's decision is
// whether to swallow the click (true) or let the toggle run:
//
//	wolf + dye: owner+diff → repaint; owner+same → super (no toggle,
//	  the toggle arm lives in the !dyes branch); !owner → super,
//	  isOwnedBy gate fails. Every dye case swallows.
//	cat + dye: owner+diff → repaint; owner+same → super → the
//	  !consumesAction toggle fires (return false); !owner → swallow.
func (s *Server) tamableCollarDye(sess *Session, eid int32, hand int32) bool {
	s.entities.mu.RLock()
	e, ok := s.entities.byID[eid]
	s.entities.mu.RUnlock()
	if !ok || !e.Living || !e.tamed {
		return false
	}
	name, _ := EntityTypeName(e.Type)
	if name != "wolf" && name != "cat" {
		return false
	}
	held, hslot := sess.stackForHand(hand)
	if held.Empty() {
		return false
	}
	iname, ok := itemNameOf(held.ID)
	if !ok || !isDyeItem(iname) {
		return false
	}
	if e.ownerUUID != sess.uuid {
		return true // swallow — non-owner dye does nothing
	}
	color := int32(-1)
	for i, n := range dyeColorName {
		if iname == n+"_dye" {
			color = int32(i)
			break
		}
	}
	if color < 0 || color == collarColorValue(e) {
		// Same color: wolf swallows (super.mobInteract's PASS, no
		// toggle arm reached); cat falls through to the toggle.
		return name == "wolf"
	}
	e.CollarColor = color
	e.CollarColorSet = true
	e.PersistenceRequired = true
	e.MetaDirty = true
	if sess.mode() == GameModeSurvival || sess.mode() == GameModeAdventure {
		sess.consumeSlot(hslot, 1)
	}
	return true
}

// wolfArmorInteract is the BODY-slot pair inside Wolf.mobInteract's
// !collarDyes||!isOwnedBy branch — it never runs for dyes (collarDye
// swallows those upstream) and gates on the owner itself:
//
//	equip: isEquippableInSlot(BODY) — wolf_armor's equippable
//	  component is slot=body + canBeEquippedBy wolf — plus
//	  !wearing && owned && !baby → setItemSlotAndDropWhenKilled
//	  (guaranteed drop) + itemStack.consume.
//	repair: isInSittingPose && wearing && owned && armor damaged &&
//	  item.isValidRepairItem (armadillo_scute) → itemStack.shrink
//	  (consumes even in creative — shrink, not consume) +
//	  setDamageValue(dmg - max*0.125) + item.wolf_armor.repair.
func (s *Server) wolfArmorInteract(sess *Session, eid int32, hand int32) bool {
	s.entities.mu.RLock()
	e, ok := s.entities.byID[eid]
	s.entities.mu.RUnlock()
	if !ok || !e.Living || !e.tamed {
		return false
	}
	name, _ := EntityTypeName(e.Type)
	if name != "wolf" {
		return false
	}
	held, hslot := sess.stackForHand(hand)
	if held.Empty() {
		return false
	}
	iname, ok := itemNameOf(held.ID)
	if !ok {
		return false
	}
	owner := e.ownerUUID == sess.uuid
	if iname == "wolf_armor" {
		if !owner || e.Baby || !e.BodyItem.Empty() {
			// The armor check fails the gate: vanilla falls to
			// super.mobInteract → the owner toggle (a non-dye item
			// DOES toggle). Don't swallow.
			return false
		}
		if wid, ok := world.ItemID("wolf_armor"); ok {
			e.BodyItem = ItemStack{ID: wid, Count: 1}
			e.markEquipDelta(6)
			if sess.mode() == GameModeSurvival || sess.mode() == GameModeAdventure {
				sess.consumeSlot(hslot, 1)
			}
		}
		return true
	}
	if iname == "armadillo_scute" {
		// The repair arm's own gate: sitting POSE (not the field) +
		// owned + wearing + damaged + the valid repair item.
		if !e.SittingPose || !owner || e.BodyItem.Empty() {
			return false
		}
		ain, aok := itemNameOf(e.BodyItem.ID)
		if !aok || ain != "wolf_armor" || e.BodyItem.Damage <= 0 {
			return false
		}
		maxD, dok := damageableItems["wolf_armor"]
		if !dok {
			return false
		}
		it := e.BodyItem
		unit := int32(float64(maxD) * 0.125)
		it.Damage -= unit
		if it.Damage < 0 {
			it.Damage = 0
		}
		e.BodyItem = it
		e.markEquipDelta(6)
		// itemStack.shrink — vanilla consumes in every mode here.
		sess.consumeSlot(hslot, 1)
		// playSound(WOLF_ARMOR_REPAIR) — a POSITIONAL packet at the
		// wolf, adult voice pitch.
		s.playSoundAt(e.Dim, e.X, e.Y, e.Z, sndWolfArmorRepair, 1,
			float32((rand.Float32()-rand.Float32())*0.2)+1)
		return true
	}
	return false
}

// tamableSitToggle is the post-tame mobInteract arm every TamableAnimal
// shares: an owner's click that no other handler consumed flips
// setOrderedToSit — navigation.stop, setTarget(null), and the idx18
// sit bit toggling on the wire. Vanilla's gate order matters: breed
// food still feeds first (feedAnimal ran above and consumed), collar
// dyes repaint on wolf/cat, wolf armor equips — those items don't
// reach the toggle, so the toggle skips them all.
func (s *Server) tamableSitToggle(sess *Session, eid int32, hand int32) {
	s.entities.mu.RLock()
	e, ok := s.entities.byID[eid]
	s.entities.mu.RUnlock()
	if !ok || !e.Living || !e.tamed {
		return
	}
	if e.ownerUUID != sess.uuid {
		return
	}
	name, _ := EntityTypeName(e.Type)
	// A tame mount's primary and secondary interactions select a seat or
	// inventory. Neither changes the order to sit.
	if name != "cat" && name != "parrot" && name != "wolf" {
		return
	}
	held, _ := sess.stackForHand(hand)
	if !held.Empty() {
		iname, ok := itemNameOf(held.ID)
		if !ok {
			return
		}
		// isFood consumes first (the breed food map is each
		// type's food tag — bones are NOT wolf food, so a tamed
		// wolf right-clicked with a bone still toggles); collar
		// dyes and wolf armor have their own arms — none toggle.
		if bf, ok := animalFood[name]; ok && bf[iname] {
			return
		}
		if name == "wolf" && (isDyeItem(iname) || iname == "wolf_armor") {
			// Unreachable for dyes (collarDye swallows every wolf
			// case); wolf armor's equip arm is unimplemented, so it
			// still never toggles. Cat is absent on purpose: its
			// same-color dye legitimately toggles — the repaint
			// arm's fallthrough lands here.
			return
		}
		if name == "parrot" && iname == "cookie" {
			// PARROT_POISONOUS_FOOD: the poison arm, not the toggle.
			return
		}
	}
	e.Sitting = !e.Sitting
	e.MetaDirty = true
	// setOrderedToSit's tail: jumping false, navigation.stop,
	// setTarget(null) — the wolf drops whatever it stalked.
	e.AngryAt = [16]byte{}
	e.AngryUntil = -1
}

// interactEntityAdv resolves the clicked entity's type name and the
// held item for the player_interacted_with_entity trigger.
func (s *Server) interactEntityAdv(sess *Session, eid int32, hand int32) {
	s.entities.mu.RLock()
	e := s.entities.byID[eid]
	etype, ok := "", false
	if e != nil {
		etype, ok = EntityTypeName(e.Type)
	}
	s.entities.mu.RUnlock()
	if !ok {
		return
	}
	held, _ := sess.stackForHand(hand)
	heldName := ""
	if n, ok := itemNameOf(held.ID); ok && !held.Empty() {
		heldName = n
	}
	s.firePlayerInteractedEntity(sess, etype, heldName)
}

// fishBuckets maps the bucketable fish entity names to the filled
// bucket item — vanilla's water-bucket-on-fish pickup.
var fishBuckets = map[string]string{
	"cod":           "cod_bucket",
	"salmon":        "salmon_bucket",
	"pufferfish":    "pufferfish_bucket",
	"tropical_fish": "tropical_fish_bucket",
	"axolotl":       "axolotl_bucket",
	"tadpole":       "tadpole_bucket",
}

// bucketFish implements the water-bucket-on-live-fish pickup: the entity
// despawns and the fill sound plays. In creative the water bucket stays
// in hand and the fish bucket goes into a free storage slot if available;
// survival replaces the water bucket.
//
// Vanilla 26.2's Bucketable.bucketMobPickup bytecode does fire
// FILLED_BUCKET.trigger(ServerPlayer, bucketStack) before discard(),
// but the criterion never lands: measured on a live jar, bucketed cod
// leaves tactical_fishing/cod_bucket=false even after the advancement
// was made visible by granting its parent — apparently a vanilla-side
// trigger bug in 26.2. Wire parity is therefore to emit nothing, so the
// fireFilledBucket call below stays commented out (keep the helper; it
// is also the correct path for any future fixed version).
func (s *Server) bucketFish(sess *Session, eid int32, hand int32) {
	s.entities.mu.RLock()
	e := s.entities.byID[eid]
	if e == nil || e.Dying {
		s.entities.mu.RUnlock()
		return
	}
	name, ok := EntityTypeName(e.Type)
	dim := e.Dim
	s.entities.mu.RUnlock()
	if !ok {
		return
	}
	bucket, ok := fishBuckets[name]
	if !ok {
		return
	}
	held, hslot := sess.stackForHand(hand)
	if heldName, ok := itemNameOf(held.ID); !ok || heldName != "water_bucket" {
		return
	}
	outID, ok := world.ItemID(bucket)
	if !ok {
		return
	}
	// Bucketable.saveDefaultDataToBucketTag: the custom name copies
	// onto the bucket stack as a component, and the caught mob's
	// health/flags (plus Age for tadpole/axolotl) travel in
	// bucket_entity_data. Remove happens after this snapshot.
	filled := ItemStack{ID: outID, Count: 1, BucketEntity: bucketEntityDataString(e, name)}
	if name == "salmon" {
		filled.SalmonSize = salmonVariantName(salmonVariantID(e.VariantName))
	}
	if name == "axolotl" {
		filled.AxolotlVariant = axolotlVariantName(e.Variant)
	}
	if name == "tropical_fish" {
		variant := repackTropicalVariant(e.Variant)
		filled.TropicalPattern = tropicalPatternName(variant & 0xffff)
		filled.TropicalBaseColor = tropicalColorName(variant >> 16 & 0xff)
		filled.TropicalPatternColor = tropicalColorName(variant >> 24 & 0xff)
	}
	if e.CustomName != "" {
		filled.Name, filled.NameComp = e.CustomName, e.CustomNameComp
		if e.CustomNameComp {
			setItemCustomName(&filled, componentNBTValue(e.CustomName, true))
		}
	}
	if sess.mode() == GameModeCreative {
		slot := sess.firstEmptySlot()
		if slot >= 0 {
			sess.setStack(slot, filled)
			_ = s.sendContainerSlot(sess, slot, sess.stackAt(slot))
		}
	} else {
		sess.setStack(hslot, filled)
		_ = s.sendContainerSlot(sess, hslot, sess.stackAt(hslot))
	}
	// See the note above: vanilla 26.2 never awards filled_bucket here.
	// s.fireFilledBucket(sess, bucket)
	s.entities.Remove(eid)
	s.broadcastEntityRemoveIn(dim, nil, []int32{eid})
	s.broadcastAttackSound(sess, 232) // minecraft:item.bucket.fill_fish
}
