package server

// dispense.go — DispenserBlock + DropperBlock: the TRIGGERED latch on
// neighborChanged (a rising edge while untriggered schedules the
// dispense 4 ticks out; falling edge unlatches), the tick's
// dispenseFrom — a uniform pick among non-empty slots — and the two
// eject paths: a dropper pushes one item into the container at its
// mouth (HopperBlockEntity.addItem), otherwise both throw the item
// as an entity. Dispensers first try the selected item's behavior
// and fall back to ejecting an item.

import (
	"math/rand"
	"mc-go/internal/world"
	"strconv"
	"strings"
)

// rsDispenserNeighbor is DispenserBlock.neighborChanged, which
// DropperBlock inherits: powered covers the QC cell above too.
func (s *Server) rsDispenserNeighbor(d *dimension, pos world.Pos, blk world.Block) {
	powered := rsHasNeighborSignal(d, pos) ||
		rsHasNeighborSignal(d, world.Pos{X: pos.X, Y: pos.Y + 1, Z: pos.Z})
	triggered := rsPropsOf(blk)("triggered") == "true"
	switch {
	case powered && !triggered:
		s.ticks.schedule(schedKey{dim: d.name, pos: pos, kind: tickBlock},
			s.TickCount()+4)
		if nb, ok := world.WithProperty(blk, "triggered", "true"); ok {
			s.rsWriteBlockFlag2(d, pos, nb)
		}
	case !powered && triggered:
		if nb, ok := world.WithProperty(blk, "triggered", "false"); ok {
			s.rsWriteBlockFlag2(d, pos, nb)
		}
	}
}

// dispenseFrom is DispenserBlock.tick's body (and DropperBlock's
// override of it): an empty store fails with the 1001 click; a filled
// one picks a random non-empty slot and acts on one item.
func (s *Server) dispenseFrom(d *dimension, pos world.Pos, blk world.Block) {
	owner, _ := world.StateOwner(blk)
	name := strings.TrimPrefix(owner, "minecraft:")
	c := s.containerAt(d, pos)
	if c == nil {
		return
	}
	d.containers.mu.Lock()
	filled := 0
	for i := range c.slots {
		if !c.slots[i].Empty() {
			filled++
		}
	}
	slot := -1
	if filled > 0 {
		k := rand.Intn(filled)
		for i := range c.slots {
			if c.slots[i].Empty() {
				continue
			}
			if k == 0 {
				slot = i
				break
			}
			k--
		}
	}
	if slot < 0 {
		d.containers.mu.Unlock()
		// Empty store: the fail click (levelEvent 1001), nothing else.
		s.broadcastLevelEvent(d.name, 1001, pos, 0)
		return
	}
	st := c.slots[slot]
	d.containers.mu.Unlock()
	if st.Empty() {
		return
	}
	facing, ok := rsDirOfName[rsPropsOf(blk)("facing")]
	if !ok {
		return
	}
	front := rsShiftPos(pos, facing)
	if name == "dropper" {
		// DropperBlock.dispenseFrom: a container at the mouth eats one
		// item via the hopper insert path (sided rules included) —
		// quietly, no dispense sound — and only falls back to the
		// entity throw when the mouth has no container.
		fb := d.w.GetBlock(front)
		_, isCont := containerSpecFor(fb)
		isCont = isCont || isChestBlock(fb) || isHopperBlock(fb) ||
			isFurnaceBlock(fb)
		if isCont {
			one := st
			one.Count = 1
			d.hoppers.mu.Lock()
			inserted := s.hopperInsert(d, front, pos, one)
			d.hoppers.mu.Unlock()
			if inserted {
				d.containers.mu.Lock()
				removeOne(&c.slots[slot])
				d.containers.mu.Unlock()
				s.rsContainerChanged(d, pos)
				s.rsContainerChanged(d, front)
			}
			return
		}
	}
	itemName, _ := world.ItemName(st.ID)
	switch {
	case itemName == "bucket":
		// DispenseItemBehavior$4: a BucketPickup at the mouth fills
		// the bucket — water/lava source → *_bucket, powder snow →
		// powder_snow_bucket; otherwise the plain throw.
		fb := d.w.GetBlock(front)
		fk, lvl, isFl := fluidOf(fb)
		var fill string
		switch {
		case isFl && lvl == 0 && fk == fluidWater:
			fill = "water_bucket"
		case isFl && lvl == 0 && fk == fluidLava:
			fill = "lava_bucket"
		default:
			if bname, ok := blockNameAt(d, front); ok && bname == "powder_snow" {
				fill = "powder_snow_bucket"
			}
		}
		if fill != "" {
			s.setSilentBlock(d, front, world.Air)
			s.rsNeighborFanOut(d, front)
			if fid, ok := world.ItemIDs[fill]; ok {
				// consumeWithRemainder: one bucket shrinks off, the
				// filled bucket lands in the dispenser (thrown when
				// full).
				d.containers.mu.Lock()
				removeOne(&c.slots[slot])
				rem := ItemStack{ID: fid, Count: 1}
				slotsInsert(c.slots, &rem)
				d.containers.mu.Unlock()
				if rem.Count > 0 {
					s.spawnItemDrop(d.name, front, rem)
				}
			}
			s.rsContainerChanged(d, pos)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
	case dispenseFluidItem[itemName] != "":
		// DispenseItemBehavior$3 — emptyContents at the mouth:
		// water/lava/powder_snow place their fluid block; fish
		// buckets spawn their fish too (entity half deferred).
		placed := dispenseFluidItem[itemName]
		if fb := d.w.GetBlock(front); fb == world.Air || world.NonSolid(fb) {
			if nb, ok := world.BlockStateOf(placed, nil); ok {
				s.setSilentBlock(d, front, nb)
				s.wakeFluids(d, front)
				s.rsNeighborFanOut(d, front)
				// MobBucketItem.checkExtraContent: the fish spawns at
				// the cell the water just filled (the dispenser has no
				// player, so ENTITY_PLACE has no source).
				if mob := mobBucketEntity[itemName]; mob != "" {
					s.spawnMobBucket(d, front, mob, nil, st)
				}
			}
		}
		bid, ok := world.ItemIDs["bucket"]
		d.containers.mu.Lock()
		removeOne(&c.slots[slot])
		if ok {
			rem := ItemStack{ID: bid, Count: 1}
			slotsInsert(c.slots, &rem)
			if rem.Count > 0 {
				s.spawnItemDrop(d.name, front, rem)
			}
		}
		d.containers.mu.Unlock()
		s.rsContainerChanged(d, pos)
		s.broadcastLevelEvent(d.name, 1000, pos, 0)
		s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
		return
	case dispenseMinecartEntity[itemName] != "":
		// MinecartDispenseItemBehavior: the mouth (or the cell below
		// it) must hold a rail — anything else falls back to the
		// default item throw.
		rail, slope := false, false
		fb := d.w.GetBlock(front)
		target := front
		if rn, ok := blockNameAt(d, front); ok && dispenseRailBlocks[rn] {
			rail = true
			slope = dispenseSlopeShape[rsPropsOf(fb)("shape")]
		} else if fb == world.Air {
			below := world.Pos{X: front.X, Y: front.Y - 1, Z: front.Z}
			if rn, ok := blockNameAt(d, below); ok && dispenseRailBlocks[rn] {
				rail = true
				target = below
				slope = dispenseSlopeShape[rsPropsOf(d.w.GetBlock(below))("shape")]
			}
		}
		if rail {
			s.spawnDispensedMinecart(d, target, slope, dispenseMinecartEntity[itemName])
			s.dispenseConsume(d, pos, c, slot)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
	case dispenseBoatEntity[itemName] != "":
		// BoatDispenseItemBehavior: the mouth must be water, or air
		// over water — any other front falls back to the throw.
		fk, _, isFl := fluidOf(d.w.GetBlock(front))
		target := front
		if !(isFl && fk == fluidWater) {
			fb := d.w.GetBlock(front)
			below := world.Pos{X: front.X, Y: front.Y - 1, Z: front.Z}
			fk2, _, isFl2 := fluidOf(d.w.GetBlock(below))
			if fb == world.Air && isFl2 && fk2 == fluidWater {
				target = below
				isFl = true
			} else {
				isFl = false
			}
		}
		if isFl {
			s.spawnDispensedBoat(d, target, dispenseBoatEntity[itemName])
			s.dispenseConsume(d, pos, c, slot)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
	case itemName == "tnt":
		// DispenseItemBehavior$6: the TNT item primes an entity at
		// the mouth (tnt_explodes=false fails it silently).
		if s.gameRuleBool("minecraft:tnt_explodes") {
			fc := frontCenter(front)
			s.primeTntAt(d, fc[0], fc[1], fc[2], tntFuseTicks)
			s.dispenseConsume(d, pos, c, slot)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
		}
		return
	case strings.HasSuffix(itemName, "_spawn_egg"):
		// SpawnEggItemBehavior: the mob spawns at the mouth cell.
		entName := strings.TrimSuffix(itemName, "_spawn_egg")
		if et, ok := EntityTypeID(entName); ok {
			e := s.entities.Spawn(&Entity{
				Type: et,
				Dim:  d.name,
				X:    float64(front.X) + 0.5,
				Y:    float64(front.Y),
				Z:    float64(front.Z) + 0.5,
			})
			s.broadcastEntitySpawn(nil, *e)
			s.dispenseConsume(d, pos, c, slot)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
	case itemName == "shulker_box" || strings.HasSuffix(itemName, "_shulker_box"):
		// ShulkerBoxDispenseBehavior — the box places as a block at
		// the mouth when the cell is replaceable.
		fb := d.w.GetBlock(front)
		if fb == world.Air || world.NonSolid(fb) {
			if nb, ok := world.BlockStateOf(itemName, nil); ok {
				s.setSilentBlock(d, front, nb)
				s.rsNeighborFanOut(d, front)
				s.dispenseConsume(d, pos, c, slot)
				s.broadcastLevelEvent(d.name, 1000, pos, 0)
				s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
				return
			}
		}
		return
	case itemName == "potion":
		// DispenseItemBehavior$13: a water potion converts a
		// convertable_to_mud block at the mouth to mud and leaves a
		// glass bottle.
		if st.Potion == "water" {
			if bn, ok := blockNameAt(d, front); ok && dispenseToMud[bn] {
				if nb, ok := world.BlockStateOf("mud", nil); ok {
					s.setSilentBlock(d, front, nb)
					s.rsNeighborFanOut(d, front)
				}
				if bid, ok := world.ItemIDs["glass_bottle"]; ok {
					d.containers.mu.Lock()
					removeOne(&c.slots[slot])
					rem := ItemStack{ID: bid, Count: 1}
					slotsInsert(c.slots, &rem)
					d.containers.mu.Unlock()
					if rem.Count > 0 {
						s.spawnItemDrop(d.name, front, rem)
					}
				}
				s.rsContainerChanged(d, pos)
				s.broadcastLevelEvent(d.name, 1000, pos, 0)
				s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
				return
			}
		}
	case itemName == "glass_bottle":
		// DispenseItemBehavior$9: BEEHIVES tag + honey_level>=5 at
		// the mouth → honey_bottle + releaseBeesAndResetHoneyLevel
		// (BEE_RELEASED — no campfire check, no harvester);
		// otherwise a water source fills the bottle to water.
		fb := d.w.GetBlock(front)
		if bn, ok := blockNameAt(d, front); ok && (bn == "beehive" || bn == "bee_nest") {
			if hl, err := strconv.Atoi(rsPropsOf(fb)("honey_level")); err == nil && hl >= 5 {
				s.releaseBeesAndResetHoneyLevel(d, front, fb, nil, beeReleaseReleased)
				if fid, ok := world.ItemIDs["honey_bottle"]; ok {
					d.containers.mu.Lock()
					removeOne(&c.slots[slot])
					rem := ItemStack{ID: fid, Count: 1}
					slotsInsert(c.slots, &rem)
					d.containers.mu.Unlock()
					if rem.Count > 0 {
						s.spawnItemDrop(d.name, front, rem)
					}
				}
				s.rsContainerChanged(d, pos)
				s.broadcastLevelEvent(d.name, 1000, pos, 0)
				s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
				return
			}
		}
		fk, lvl, isFl := fluidOf(d.w.GetBlock(front))
		if isFl && fk == fluidWater && lvl == 0 {
			s.setSilentBlock(d, front, world.Air)
			s.rsNeighborFanOut(d, front)
			if fid, ok := world.ItemIDs["potion"]; ok {
				d.containers.mu.Lock()
				removeOne(&c.slots[slot])
				rem := ItemStack{ID: fid, Count: 1, Potion: "water"}
				slotsInsert(c.slots, &rem)
				d.containers.mu.Unlock()
				if rem.Count > 0 {
					s.spawnItemDrop(d.name, front, rem)
				}
			}
			s.rsContainerChanged(d, pos)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
	case itemName == "glowstone":
		// DispenseItemBehavior$10: charge a respawn anchor at the
		// mouth (charge < 4) and shrink.
		fb := d.w.GetBlock(front)
		if bn, ok := blockNameAt(d, front); ok && bn == "respawn_anchor" {
			if cv, err := strconv.Atoi(rsPropsOf(fb)("charges")); err == nil && cv < 4 {
				if nb, ok := world.WithProperty(fb, "charges", strconv.Itoa(cv+1)); ok {
					s.rsWriteBlockFlag2(d, front, nb)
					s.dispenseConsume(d, pos, c, slot)
				}
				s.broadcastLevelEvent(d.name, 1000, pos, 0)
				s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
				return
			}
			return
		}
	case itemName == "honeycomb":
		// DispenseItemBehavior$12: wax a waxable copper variant at
		// the mouth (same name with the waxed_ prefix).
		if bn, ok := blockNameAt(d, front); ok && dispenseWaxable[bn] {
			if nb, ok := world.BlockStateOf("waxed_"+bn, nil); ok {
				s.rsWriteBlockFlag2(d, front, nb)
				s.dispenseConsume(d, pos, c, slot)
				s.broadcastLevelEvent(d.name, 1000, pos, 0)
				s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
				return
			}
		}
		return
	case itemName == "shears":
		// ShearsDispenseItemBehavior: shear a full beehive/nest at
		// the mouth → honeycomb drop + releaseBeesAndResetHoneyLevel
		// (BEE_RELEASED); otherwise a Shearable entity in the mouth
		// cell (sheep only for now — mooshroom/snow-golem/bogged
		// shear paths deferred).
		fb := d.w.GetBlock(front)
		if bn, ok := blockNameAt(d, front); ok && (bn == "beehive" || bn == "bee_nest") {
			if hl, err := strconv.Atoi(rsPropsOf(fb)("honey_level")); err == nil && hl >= 5 {
				s.releaseBeesAndResetHoneyLevel(d, front, fb, nil, beeReleaseReleased)
				if hid, ok := world.ItemIDs["honeycomb"]; ok {
					s.spawnItemDrop(d.name, front, ItemStack{ID: hid, Count: 3})
				}
				s.broadcastLevelEvent(d.name, 1000, pos, 0)
				s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
				return
			}
			return
		}
		if bog := s.livingAtMouth(d, front, "bogged"); bog != nil && !bog.Sheared {
			// Bogged.shear: playSound(BOGGED_SHEAR, source) first — the
			// dispenser passes SoundSource.BLOCKS — then the BOGGED_SHEAR
			// loot (2 rolls x {1 brown + 1 red mushroom}) + DATA_SHEARED.
			s.playSoundEntity(d.name, bog.ID, 184, 4, 1, 1, nil)
			bog.Sheared = true
			s.broadcastEntityMetadata(bog.ID, encodeLivingMetadata(bog, nil))
			at := world.Pos{X: int(bog.X), Y: int(bog.Y), Z: int(bog.Z)}
			// shearing/bogged: rolls 2 over a 2-entry pool — each
			// roll picks brown or red mushroom uniformly.
			for i := 0; i < 2; i++ {
				iname := "brown_mushroom"
				if s.rng.intn(2) == 0 {
					iname = "red_mushroom"
				}
				if pid, ok := world.ItemIDs[iname]; ok {
					s.spawnItemDrop(d.name, at, ItemStack{ID: pid, Count: 1})
				}
			}
			s.wearContainerSlot(d, pos, c, slot, 1)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
		if mush := s.livingAtMouth(d, front, "mooshroom"); mush != nil {
			// MushroomCow.shear: playSound(MOOSHROOM_SHEAR, BLOCKS),
			// then convertTo(COW) at the same spot — the mooshroom
			// despawns, a cow spawns — and the shearing table drops
			// 5 of the variant's mushroom. finalizeConversion's
			// lambda emits the EXPLOSION puff at the mob center.
			s.playSoundEntity(d.name, mush.ID, 989, 4, 1, 1, nil)
			s.broadcastParticles(d.name, 30, mush.X, mush.Y+0.5, mush.Z, 0, 0, 0, 0, 1) // explosion
			mushName := "red_mushroom"
			if mush.MooshroomVariant == 1 {
				mushName = "brown_mushroom"
			}
			at := world.Pos{X: int(mush.X), Y: int(mush.Y), Z: int(mush.Z)}
			s.entities.Remove(mush.ID)
			s.broadcastEntityRemoveIn(d.name, nil, []int32{mush.ID})
			if et, ok := EntityTypeID("cow"); ok {
				cow := s.entities.Spawn(&Entity{
					Type:      et,
					Dim:       d.name,
					X:         mush.X,
					Y:         mush.Y,
					Z:         mush.Z,
					Living:    true,
					Health:    10,
					MaxHealth: 10,
					NoAI:      mush.NoAI,
				})
				s.broadcastEntitySpawnIn(d.name, nil, *cow)
			}
			for i := 0; i < 5; i++ {
				if pid, ok := world.ItemIDs[mushName]; ok {
					s.spawnItemDrop(d.name, at, ItemStack{ID: pid, Count: 1})
				}
			}
			s.wearContainerSlot(d, pos, c, slot, 1)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
		if sg := s.livingAtMouth(d, front, "snow_golem"); sg != nil && sg.Pumpkin {
			// SnowGolem.shear: playSound(SNOW_GOLEM_SHEAR, BLOCKS), then
			// SHEAR_SNOW_GOLEM drops the carved pumpkin at the golem
			// and clears the pumpkin flag.
			s.playSoundEntity(d.name, sg.ID, 1574, 4, 1, 1, nil)
			sg.Pumpkin = false
			s.broadcastEntityMetadata(sg.ID, encodeLivingMetadata(sg, nil))
			if pid, ok := world.ItemIDs["carved_pumpkin"]; ok {
				s.spawnItemDrop(d.name, world.Pos{X: int(sg.X), Y: int(sg.Y), Z: int(sg.Z)},
					ItemStack{ID: pid, Count: 1})
			}
			s.wearContainerSlot(d, pos, c, slot, 1)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
		if sheep := s.livingAtMouth(d, front, "sheep"); sheep != nil && !sheep.Sheared {
			// Sheep.shear: playSound(SHEEP_SHEAR, BLOCKS), then the
			// SHEAR_SHEEP loot table (1-3 wool of the sheep's color —
			// mc-go sheep are always white).
			s.playSoundEntity(d.name, sheep.ID, 1441, 4, 1, 1, nil)
			sheep.Sheared = true
			s.broadcastEntityMetadata(sheep.ID, encodeLivingMetadata(sheep, nil))
			// SHEAR_SHEEP loot table: 1-3 wool of the sheep's color
			// (mc-go sheep are always white).
			n := int32(1 + s.rng.intn(3))
			if wid, ok := world.ItemIDs["white_wool"]; ok {
				s.spawnItemDrop(d.name, world.Pos{X: int(sheep.X), Y: int(sheep.Y), Z: int(sheep.Z)},
					ItemStack{ID: wid, Count: n})
			}
			s.wearContainerSlot(d, pos, c, slot, 1)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
		s.broadcastLevelEvent(d.name, 1001, pos, 0)
		return
	case itemName == "bone_meal":
		// DispenseItemBehavior$5: BoneMealItem.growCrop at the mouth.
		// Success consumes one meal and fires event 1505 (particles,
		// data 15); a non-target front is a silent optional-fail.
		if s.bonemealGrow(d, front) {
			s.dispenseConsume(d, pos, c, slot)
			s.broadcastLevelEvent(d.name, 1505, front, 15)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
		} else {
			s.broadcastLevelEvent(d.name, 1001, pos, 0)
		}
		return
	case itemName == "carved_pumpkin" || itemName == "wither_skeleton_skull":
		// DispenseItemBehavior$7/$8: the head PLACES only when the mouth
		// is empty AND completes a golem/wither pattern
		// (CarvedPumpkinBlock.canSpawnGolem / WitherSkullBlock
		// .canSpawnMob). Either gate failing falls back to
		// dispenseEquipment — a LivingEntity in the mouth AABB takes the
		// head as its helmet; still nothing → optional-fail 1001.
		if d.w.GetBlock(front) == world.Air {
			nb, _ := world.BlockStateOf(itemName, map[string]string{
				"facing": "north", "rotation": "0",
			})
			if nb == 0 {
				nb, _ = world.BlockStateOf(itemName, nil)
			}
			s.setSilentBlock(d, front, nb)
			var spawned bool
			if itemName == "wither_skeleton_skull" {
				spawned = s.golemTryWither(d, front)
			} else {
				spawned = s.golemOnPlace(d, front, nb)
			}
			if spawned {
				s.dispenseConsume(d, pos, c, slot)
				s.broadcastLevelEvent(d.name, 1000, pos, 0)
				s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
				return
			}
			s.setSilentBlock(d, front, world.Air)
		}
		if s.dispenseEquip(d, front, itemName, st) {
			s.dispenseConsume(d, pos, c, slot)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
		s.broadcastLevelEvent(d.name, 1001, pos, 0)
		return
	case dispenseEquipSlot[itemName] != 0:
		// EquipmentDispenseItemBehavior: the first LivingEntity whose
		// box intersects the mouth AABB takes one item in the matching
		// slot; no target falls through to the default throw.
		if s.dispenseEquip(d, front, itemName, st) {
			s.dispenseConsume(d, pos, c, slot)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
	case itemName == "saddle":
		// Saddle via EquippableComponent(slot=saddle): the first
		// saddleable mount in the mouth cell takes it (pig, strider,
		// the horse family). Already-saddled or non-mounts → throw.
		if m := s.livingAtMouthPred(d, front, dispenseSaddleable); m != nil && m.SaddleItem.Empty() {
			m.SaddleItem = st.withCount(1)
			s.dispenseConsume(d, pos, c, slot)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
	case itemName == "chest":
		// DispenseItemBehavior$2: a tamed, chestless
		// AbstractChestedHorse in the mouth cell gets slot 499 — the
		// ChestedHorse flag — and the stack shrinks by one.
		if m := s.livingAtMouthPred(d, front, chestedMountTypes); m != nil && m.Tamed && !m.HasChest {
			m.HasChest = true
			s.dispenseConsume(d, pos, c, slot)
			s.broadcastLevelEvent(d.name, 1000, pos, 0)
			s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
			return
		}
	case itemName == "brush":
		// DispenseItemBehavior$11: brushOffScute on each armadillo in
		// the mouth cell — the ARMADILLO_BRUSH loot drops one scute at
		// the animal and the brush stack hurts by 16 (breaking at 64).
		arm := s.livingAtMouth(d, front, "armadillo")
		if arm == nil {
			s.broadcastLevelEvent(d.name, 1001, pos, 0)
			return
		}
		if sid, ok := world.ItemIDs["armadillo_scute"]; ok {
			s.spawnItemDrop(d.name, world.Pos{X: int(arm.X), Y: int(arm.Y), Z: int(arm.Z)},
				ItemStack{ID: sid, Count: 1})
		}
		d.containers.mu.Lock()
		it := c.slots[slot]
		it.Damage += 16
		if it.Damage >= damageableItems["brush"] {
			c.slots[slot] = ItemStack{}
		} else {
			c.slots[slot] = it
		}
		d.containers.mu.Unlock()
		s.rsContainerChanged(d, pos)
		s.broadcastLevelEvent(d.name, 1000, pos, 0)
		s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
		return
	case itemName == "flint_and_steel":
		// FlintAndSteelDispenseItemBehavior: prime a TNT/explosive
		// entity at the mouth, else place fire where it can burn,
		// else light a campfire/candle — else nothing (optional
		// behavior fails silently, the item stays).
		fb := d.w.GetBlock(front)
		if bn, ok := blockNameAt(d, front); ok && bn == "tnt" {
			s.setNaturalBlock(d, front, world.Air)
			s.primeTntBlock(d, front, tntFuseTicks)
		} else if fb == world.Air || world.NonSolid(fb) {
			// BaseFireBlock.canBePlacedAt simplified: air mouth over
			// a supporting face takes the plain fire state.
			if nb, ok := world.BlockStateOf("fire", nil); ok {
				s.setSilentBlock(d, front, nb)
				s.rsNeighborFanOut(d, front)
			}
		} else if p := rsPropsOf(fb)("lit"); p == "false" {
			if bn, ok := blockNameAt(d, front); ok &&
				(strings.HasSuffix(bn, "campfire") || strings.HasSuffix(bn, "candle")) {
				if nb, ok := world.WithProperty(fb, "lit", "true"); ok {
					s.rsWriteBlockFlag2(d, front, nb)
				}
			}
		}
		s.broadcastLevelEvent(d.name, 1000, pos, 0)
		s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
		return
	}
	if itemName == "armor_stand" {
		// DispenseItemBehavior$1: the stand spawns IN the mouth cell
		// facing the way the dispenser faces, one item consumed.
		s.spawnDispensedArmorStand(d, front, facing)
		s.dispenseConsume(d, pos, c, slot)
		s.broadcastLevelEvent(d.name, 1000, pos, 0)
		s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
		return
	}
	if entName, ok := dispenseProjectileEntity[itemName]; ok {
		// Pair the projectile before the dispenser sound and smoke.
		s.spawnDispensedProjectile(d, pos, facing, entName, st)
		s.dispenseConsume(d, pos, c, slot)
		ev := dispenseProjectileEvent[itemName]
		if ev == 0 {
			ev = 1002
		}
		s.broadcastLevelEvent(d.name, ev, pos, 0)
		s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
		return
	}
	// DefaultDispenseItemBehavior: one item thrown out of the mouth as
	// an item entity, with the 1000 click + 2000 stream animation.
	one := st
	one.Count = 1
	s.spawnItemDrop(d.name, front, one)
	s.dispenseConsume(d, pos, c, slot)
	s.rsContainerChanged(d, pos)
	s.broadcastLevelEvent(d.name, 1000, pos, 0)
	s.broadcastLevelEvent(d.name, 2000, pos, int32(facing))
}

// dispenseConsume shrinks the picked slot under the container lock —
// ItemStack.split(1) in the behavior contract.
func (s *Server) dispenseConsume(d *dimension, pos world.Pos, c *containerData, slot int) {
	d.containers.mu.Lock()
	removeOne(&c.slots[slot])
	d.containers.mu.Unlock()
	s.rsContainerChanged(d, pos)
}

// dispenseProjectileEntity maps the registerProjectileBehavior'd
// items to their projectile entity types (ThrowablePotion splits by
// potion kind — splash vs lingering — the same way
// ThrowablePotionItem.createPotion picks the entity class).
var dispenseProjectileEntity = map[string]string{
	"arrow":             "arrow",
	"tipped_arrow":      "arrow",
	"spectral_arrow":    "spectral_arrow",
	"egg":               "egg",
	"blue_egg":          "egg",
	"brown_egg":         "egg",
	"snowball":          "snowball",
	"experience_bottle": "experience_bottle",
	"splash_potion":     "splash_potion",
	"lingering_potion":  "lingering_potion",
	"fire_charge":       "small_fireball",
	"wind_charge":       "wind_charge",
	"firework_rocket":   "firework_rocket",
}

// dispenseProjectileEvent is ProjectileDispenseBehavior.playSound:
// overrideDispenseEvent.orElse(1002).
var dispenseProjectileEvent = map[string]int32{
	"fire_charge":     1018,
	"wind_charge":     1051,
	"firework_rocket": 1004,
}

// A wind charge uses its own exit point, spread and speed.
func (s *Server) spawnDispensedProjectile(d *dimension, pos world.Pos, facing rsDir, entName string, st ItemStack) {
	et, ok := EntityTypeID(entName)
	if !ok {
		return
	}
	o := rsOff[facing]
	if entName == "wind_charge" {
		at := [3]float64{float64(pos.X+o.X) + .5, float64(pos.Y+o.Y) + .5, float64(pos.Z+o.Z) + .5}
		// Draw around the cardinal direction independently on each
		// axis. There is no subsequent normalization or acceleration.
		const spread = .11485000000000001
		v := [3]float64{randTriangle(float64(o.X), spread), randTriangle(float64(o.Y), spread), randTriangle(float64(o.Z), spread)}
		s.launchWindCharge(d.name, at, v, nil)
		return
	}
	px := float64(pos.X) + 0.5 + float64(o.X)*0.7
	py := float64(pos.Y) + 0.5 + float64(o.Y)*0.7 + 0.1
	pz := float64(pos.Z) + 0.5 + float64(o.Z)*0.7
	// Projectile.shoot: normalize(dir + triangle(0.0172275*6) jitter)
	// * 1.1 — the facing is axis-aligned so it is already a unit vec.
	const u = 0.0172275 * 6.0
	vx := (float64(o.X) + (rand.Float64()-rand.Float64())*u) * 1.1
	vy := (float64(o.Y) + (rand.Float64()-rand.Float64())*u) * 1.1
	vz := (float64(o.Z) + (rand.Float64()-rand.Float64())*u) * 1.1
	var fuse int32
	var atAngle bool
	if entName == "firework_rocket" {
		// Dispensed rockets come from asProjectile — shot-at-angle,
		// lifetime rolled off the stack's flight duration.
		fuse = rocketLifetime(st)
		atAngle = true
	}
	e := s.entities.Spawn(&Entity{
		Type:        et,
		Dim:         d.name,
		X:           px,
		Y:           py,
		Z:           pz,
		MotionX:     vx,
		MotionY:     vy,
		MotionZ:     vz,
		Fuse:        fuse,
		ShotAtAngle: atAngle,
	})
	s.broadcastEntitySpawn(nil, *e)
	// The dispensed rocket carries its item and shot-at-angle flag
	// in entity data.
	if entName == "firework_rocket" {
		e.Item = st
		s.broadcastEntityMetadata(e.ID, encodeRocketMetadata(e))
	}
	// ThrownItemEntity carries its item for rendering; the arrow
	// types take no entity data.
	switch entName {
	case "egg", "snowball", "experience_bottle",
		"splash_potion", "lingering_potion":
		one := st
		one.Count = 1
		e.Item = one
		s.broadcastEntityMetadata(e.ID, encodeItemMetadata(one))
	}
	// Potions carry their contents into the splash/cloud fields.
	if entName == "splash_potion" || entName == "lingering_potion" {
		e.splashPotion = st.Potion
		for _, eff := range splashPotionContents[st.Potion] {
			if eid, ok := MobEffectID(eff.name); ok {
				if e.Effects == nil {
					e.Effects = map[int32]mobEffectInst{}
				}
				e.Effects[eid] = mobEffectInst{amplifier: eff.amp,
					expiry: s.gameTime() + int64(eff.dur)}
			}
		}
	}
}

// spawnDispensedArmorStand is DispenseItemBehavior$1: the stand lands
// in the cell the dispenser faces, yaw aligned to the dispenser.
func (s *Server) spawnDispensedArmorStand(d *dimension, front world.Pos, facing rsDir) {
	et, ok := EntityTypeID("armor_stand")
	if !ok {
		return
	}
	e := s.entities.Spawn(&Entity{
		Type: et,
		Dim:  d.name,
		X:    float64(front.X) + 0.5,
		Y:    float64(front.Y),
		Z:    float64(front.Z) + 0.5,
		Yaw:  rsDirToYRot(facing),
	})
	s.broadcastEntitySpawn(nil, *e)
}

// rsDirToYRot is Direction.toYRot — south 0, west 90, north 180,
// east 270; up/down keep the last yaw (0 here).
func rsDirToYRot(d rsDir) float32 {
	switch d {
	case rsSouth:
		return 0
	case rsWest:
		return 90
	case rsNorth:
		return 180
	case rsEast:
		return 270
	}
	return 0
}

// dispenseFluidItem — DispensibleContainerItem bucket families: the
// block each places at the mouth. Fish-mob buckets also spawn the
// fish itself (deferred — the water half still lands).
var dispenseFluidItem = map[string]string{
	"water_bucket":         "water",
	"lava_bucket":          "lava",
	"powder_snow_bucket":   "powder_snow",
	"salmon_bucket":        "water",
	"cod_bucket":           "water",
	"pufferfish_bucket":    "water",
	"tropical_fish_bucket": "water",
	"axolotl_bucket":       "water",
	"tadpole_bucket":       "water",
}

var dispenseMinecartEntity = map[string]string{
	"minecart":               "minecart",
	"chest_minecart":         "chest_minecart",
	"furnace_minecart":       "furnace_minecart",
	"tnt_minecart":           "tnt_minecart",
	"hopper_minecart":        "hopper_minecart",
	"command_block_minecart": "command_block_minecart",
}

var dispenseRailBlocks = map[string]bool{
	"rail": true, "powered_rail": true,
	"detector_rail": true, "activator_rail": true,
}

var dispenseSlopeShape = map[string]bool{
	"ascending_east": true, "ascending_west": true,
	"ascending_north": true, "ascending_south": true,
}

var dispenseBoatEntity = map[string]string{
	"oak_boat": "oak_boat", "spruce_boat": "spruce_boat",
	"birch_boat": "birch_boat", "jungle_boat": "jungle_boat",
	"dark_oak_boat": "dark_oak_boat", "acacia_boat": "acacia_boat",
	"cherry_boat": "cherry_boat", "mangrove_boat": "mangrove_boat",
	"pale_oak_boat": "pale_oak_boat", "bamboo_raft": "bamboo_raft",
	"oak_chest_boat": "oak_chest_boat", "spruce_chest_boat": "spruce_chest_boat",
	"birch_chest_boat": "birch_chest_boat", "jungle_chest_boat": "jungle_chest_boat",
	"dark_oak_chest_boat": "dark_oak_chest_boat", "acacia_chest_boat": "acacia_chest_boat",
	"cherry_chest_boat": "cherry_chest_boat", "mangrove_chest_boat": "mangrove_chest_boat",
	"pale_oak_chest_boat": "pale_oak_chest_boat", "bamboo_chest_raft": "bamboo_chest_raft",
}

// spawnDispensedMinecart — createMinecart at the rail offset:
// flat rail y+0.1, slope y+0.6 (or the below-rail variants —0.9/—0.4
// folded in via the target cell).
func (s *Server) spawnDispensedMinecart(d *dimension, target world.Pos, slope bool, entName string) {
	et, ok := EntityTypeID(entName)
	if !ok {
		return
	}
	y := float64(target.Y) + 0.1
	if slope {
		y = float64(target.Y) + 0.6
	}
	e := s.entities.Spawn(&Entity{
		Type: et,
		Dim:  d.name,
		X:    float64(target.X) + 0.5,
		Y:    y,
		Z:    float64(target.Z) + 0.5,
	})
	s.broadcastEntitySpawn(nil, *e)
}

// spawnDispensedBoat — the boat lands floating on the water surface.
func (s *Server) spawnDispensedBoat(d *dimension, target world.Pos, entName string) {
	et, ok := EntityTypeID(entName)
	if !ok {
		return
	}
	e := s.entities.Spawn(&Entity{
		Type: et,
		Dim:  d.name,
		X:    float64(target.X) + 0.5,
		Y:    float64(target.Y) + 1.0,
		Z:    float64(target.Z) + 0.5,
	})
	s.broadcastEntitySpawn(nil, *e)
}

// frontCenter — the block-centre point one step out from the
// dispenser, where primed TNT spawns.
func frontCenter(pos world.Pos) [3]float64 {
	return [3]float64{float64(pos.X) + 0.5, float64(pos.Y) + 0.5, float64(pos.Z) + 0.5}
}

// dispenseWaxable — HoneycombItem.getWaxed: copper-family names that
// take a waxed_ variant (signs included).
var dispenseWaxable = func() map[string]bool {
	m := map[string]bool{}
	// The copper family: base + 3 oxidation stages per shape.
	shapes := []string{
		"copper_block", "cut_copper", "cut_copper_stairs",
		"cut_copper_slab", "chiseled_copper", "copper_grate",
		"copper_bulb", "copper_door", "copper_trapdoor",
	}
	prefixes := []string{"", "exposed_", "weathered_", "oxidized_"}
	for _, p := range prefixes {
		for _, sh := range shapes {
			name := p + sh
			if world.BlockHasName(name) && world.BlockHasName("waxed_"+name) {
				m[name] = true
			}
		}
	}
	return m
}()

var dispenseToMud = map[string]bool{
	"dirt": true, "coarse_dirt": true, "rooted_dirt": true,
}

// bonemealAgeTable — blocks where performBonemeal advances an `age`
// property: CropBlock family grows age+nextInt(2,5) clamped to the
// block's max; cocoa/sweet_berry/pitcher grow exactly +1 (their own
// performBonemeal bodies). Saplings and two-block vegetation use separate
// branches below. Nether wart is not a bonemeal target; grass-block patch
// spread and pale-moss/nylium vegetation remain unsupported.
var bonemealAgeInc25 = map[string]int{
	"wheat":            7,
	"carrots":          7,
	"potatoes":         7,
	"beetroots":        3,
	"melon_stem":       7,
	"pumpkin_stem":     7,
	"torchflower_crop": 2,
}
var bonemealAgeInc1 = map[string]int{
	"cocoa":            2,
	"sweet_berry_bush": 3,
	"pitcher_crop":     4,
}

// bonemealGrow — CropBlock.performBonemeal (+2..5, clamped at max) or the
// +1 family. torchflower_crop reaching age 2 morphs into the torchflower
// flower block, mirroring TorchflowerCropBlock.getStateForAge.
func (s *Server) bonemealGrow(d *dimension, pos world.Pos) bool {
	b := d.w.GetBlock(pos)
	name, ok := world.StateOwner(b)
	if !ok {
		return false
	}
	name = strings.TrimPrefix(name, "minecraft:")
	if grown, handled := s.bonemealDoublePlant(d, pos, name); handled {
		return grown
	}
	if name == "moss_block" {
		return s.bonemealMossPatch(d, pos)
	}
	// AzaleaBlock.isBonemealSuccess: the same 45% roll the saplings
	// make — a miss consumes nothing and fires no event.
	if name == "azalea" || name == "flowering_azalea" {
		if s.rng.nextDouble() < 0.45 {
			s.growTree(d, pos, b)
			return true
		}
		return false
	}
	// SaplingBlock.performBonemeal: a 45% roll into advanceTree — the
	// same stage-then-grow chain the random tick takes.
	_, hasStage := world.StateProperty(b, "stage")
	if hasStage && (strings.HasSuffix(name, "_sapling") || name == "mangrove_propagule") {
		if s.rng.nextDouble() < 0.45 {
			s.advanceTree(d, pos, b)
		}
		return true
	}
	age, ok := intProp(b, "age")
	if !ok {
		return false
	}
	if max, ok := bonemealAgeInc25[name]; ok {
		if age >= max {
			return false
		}
		newAge := age + 2 + s.rng.intn(4)
		if newAge > max {
			newAge = max
		}
		if name == "torchflower_crop" && newAge >= 2 {
			if fb, ok := world.BlockStateOf("torchflower", nil); ok {
				s.setNaturalBlock(d, pos, fb)
			}
			return true
		}
		if nb, ok := world.WithProperty(b, "age", strconv.Itoa(newAge)); ok {
			s.setNaturalBlock(d, pos, nb)
		}
		return true
	}
	if max, ok := bonemealAgeInc1[name]; ok {
		if age >= max {
			return false
		}
		newAge := age + 1
		if newAge > max {
			newAge = max
		}
		if nb, ok := world.WithProperty(b, "age", strconv.Itoa(newAge)); ok {
			s.setNaturalBlock(d, pos, nb)
		}
		return true
	}
	return false
}

// dispenseEquipSlot — the EquippableComponent slot each dispensable
// equippable maps to (mc-go slot ids: 2 boots, 3 legs, 4 chest, 5 head).
// Saddles/harnesses (body slot) and the chests-on-llama path ($2) are
// deferred — they take the default throw for now.
var dispenseEquipSlot = map[string]int32{
	"carved_pumpkin": equipHelmet,
	"elytra":         equipChest,
	"shield":         equipOffHand,
}

func init() {
	for _, m := range []string{"leather", "copper", "chainmail", "iron", "golden", "diamond", "netherite", "turtle"} {
		dispenseEquipSlot[m+"_helmet"] = equipHelmet
		dispenseEquipSlot[m+"_chestplate"] = equipChest
		dispenseEquipSlot[m+"_leggings"] = equipLegs
		dispenseEquipSlot[m+"_boots"] = equipBoots
	}
	// Mob heads + skull items all equip to the head slot. The
	// wither_skeleton_skull item never reaches this case — the $7
	// wither-pattern behavior owns it.
	for _, h := range []string{"zombie_head", "creeper_head", "piglin_head", "player_head", "dragon_head", "skeleton_skull", "wither_skeleton_skull"} {
		dispenseEquipSlot[h] = equipHelmet
	}
}

// dispenseEquip — EquipmentDispenseItemBehavior.dispenseEquipment:
// the first living entity whose hitbox intersects the mouth cell takes
// stack.split(1) into its slot. Mob targets would also gain
// persistence + a guaranteed drop — mc-go has no per-slot drop table
// yet, so that half is deferred.
func (s *Server) dispenseEquip(d *dimension, mouth world.Pos, itemName string, st ItemStack) bool {
	slot, ok := dispenseEquipSlot[itemName]
	if !ok || slot == 0 {
		return false
	}
	// canEquipWithDispenser is the candidate filter: the slot must be
	// EMPTY (a dispenser never swaps worn gear) and
	// canDispenserEquipIntoSlot must hold — Mob's is canPickUpLoot
	// (CanPickUpLoot NBT, default false), LivingEntity's is
	// unconditional, and ArmorStand.canUseSlot additionally refuses
	// DisabledSlots-flagged slots.
	var target *Entity
	s.entities.mu.RLock()
	for _, e := range s.entities.byID {
		if !e.Living || e.Dying || e.Dim != d.name || !e.Equips[slot].Empty() {
			continue
		}
		name, _ := EntityTypeName(e.Type)
		if name == "armor_stand" {
			if e.DisabledSlots&(1<<armorStandFilterID(slot)) != 0 {
				continue
			}
		} else if name != "player" && !s.mobCanPickUpLoot(e) {
			continue
		}
		w, h := entityBox(name)
		hw := w / 2
		if e.X-hw < float64(mouth.X)+1 && e.X+hw > float64(mouth.X) &&
			e.Z-hw < float64(mouth.Z)+1 && e.Z+hw > float64(mouth.Z) &&
			e.Y < float64(mouth.Y)+1 && e.Y+h > float64(mouth.Y) {
			target = e
			break
		}
	}
	s.entities.mu.RUnlock()
	if target == nil {
		return false
	}
	if target.Equips == nil {
		target.Equips = map[int32]ItemStack{}
	}
	one := st
	one.Count = 1
	target.Equips[slot] = one
	return true
}

// livingAtMouth — the entity scan behind dispenseEquip and the brush
// case: first living entity of the given type ("" = any) whose hitbox
// intersects the mouth cell's AABB.
func (s *Server) livingAtMouth(d *dimension, mouth world.Pos, wantType string) *Entity {
	var target *Entity
	s.entities.mu.RLock()
	for _, e := range s.entities.byID {
		if !e.Living || e.Dying || e.Dim != d.name {
			continue
		}
		name, _ := EntityTypeName(e.Type)
		if wantType != "" && name != wantType {
			continue
		}
		w, h := entityBox(name)
		hw := w / 2
		if e.X-hw < float64(mouth.X)+1 && e.X+hw > float64(mouth.X) &&
			e.Z-hw < float64(mouth.Z)+1 && e.Z+hw > float64(mouth.Z) &&
			e.Y < float64(mouth.Y)+1 && e.Y+h > float64(mouth.Y) {
			target = e
			break
		}
	}
	s.entities.mu.RUnlock()
	return target
}

// wearContainerSlot — hurtAndBreak on a container stack: damage the
// item by n, emptying the slot when it reaches max durability.
func (s *Server) wearContainerSlot(d *dimension, pos world.Pos, c *containerData, slot int, n int32) {
	d.containers.mu.Lock()
	it := c.slots[slot]
	if name, ok := world.ItemName(it.ID); ok {
		if maxDmg, dmgOK := damageableItems[name]; dmgOK {
			it.Damage += n
			if it.Damage >= maxDmg {
				c.slots[slot] = ItemStack{}
			} else {
				c.slots[slot] = it
			}
		}
	}
	d.containers.mu.Unlock()
	s.rsContainerChanged(d, pos)
}

// dispenseSaddleable — the EntityTypes whose EquippableComponent
// accepts the saddle slot (Saddleable mobs): pig, strider, and the
// mountScreenTypes family (camel + horses + llamas). Happy-ghast
// harnesses and nautilus armor are separate equip items.
var dispenseSaddleable = func() map[string]bool {
	m := map[string]bool{"pig": true, "strider": true}
	for k := range mountScreenTypes {
		m[k] = true
	}
	return m
}()

// livingAtMouthPred — the mouth-AABB entity scan keyed by a type set
// (empty set = any living entity); same walk as livingAtMouth.
func (s *Server) livingAtMouthPred(d *dimension, mouth world.Pos, want map[string]bool) *Entity {
	var target *Entity
	s.entities.mu.RLock()
	for _, e := range s.entities.byID {
		if !e.Living || e.Dying || e.Dim != d.name {
			continue
		}
		name, _ := EntityTypeName(e.Type)
		if len(want) != 0 && !want[name] {
			continue
		}
		w, h := entityBox(name)
		hw := w / 2
		if e.X-hw < float64(mouth.X)+1 && e.X+hw > float64(mouth.X) &&
			e.Z-hw < float64(mouth.Z)+1 && e.Z+hw > float64(mouth.Z) &&
			e.Y < float64(mouth.Y)+1 && e.Y+h > float64(mouth.Y) {
			target = e
			break
		}
	}
	s.entities.mu.RUnlock()
	return target
}
