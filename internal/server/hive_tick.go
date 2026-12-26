package server

import (
	"strconv"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Block entity clocks run after the level's mob pass. Only occupied
// hives need work. A controller's loading and simulation tickets must
// both cover the hive, just as for a scheduled block tick.
func (s *Server) hiveTickStep() {
	var admission scheduledAdmissions
	ready := false
	for _, d := range s.dims {
		if len(d.bees) == 0 {
			continue
		}
		if !ready {
			admission = s.scheduledAdmissionsOwned()
			ready = true
		}
		for pos, count := range d.bees {
			g := d.genericBE[pos]
			if count <= 0 || g == nil || g.id != hiveBlockID {
				continue
			}
			chunk := scheduledChunk{dim: d.name, x: pos.X >> 4, z: pos.Z >> 4}
			if admission.controllers && (!scheduledContains(admission.loading, chunk) || !scheduledContains(admission.simulation, chunk) || !chunkSpawnReady(d, chunk.x, chunk.z)) {
				continue
			}
			state := d.w.GetBlock(pos)
			if isBeeNestBlock(state) {
				s.advanceHive(d, pos, state, g, count)
			}
		}
	}
}

func (s *Server) advanceHive(d *dimension, pos world.Pos, state world.Block, g *genericBlockEntity, count int32) {
	list := hiveRecords(g.fields, count)
	keep := list.Items[:0]
	for _, v := range list.Items {
		record := v.(map[string]any)
		ticks := record["ticks_in_hive"].(int32)
		minTicks := record["min_ticks_in_hive"].(int32)
		// Eligibility uses the old value, but a bee ages and its love
		// timer decreases by the full stay, including this last tick.
		record["ticks_in_hive"] = ticks + 1
		if ticks > minTicks && s.tryHiveRelease(d, pos, state, g, record, beeReleaseTimed) != nil {
			continue
		}
		keep = append(keep, v)
	}
	if len(keep) != len(list.Items) {
		clear(list.Items[len(keep):])
		if len(keep) == 0 {
			list = nbt.List{}
			delete(d.bees, pos)
		} else {
			list.Items = keep
			d.bees[pos] = int32(len(keep))
		}
	}
	g.fields["bees"] = list
	if len(keep) > 0 && s.rng.nextDouble() < 0.005 {
		if sound, ok := soundEventIDs["block.beehive.work"]; ok {
			s.playSoundSrc(d.name, float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5, sound, 4, 1, 1, nil)
		}
	}
}

// The level supplies a fresh position and identity. Stored movement,
// equipment and hive tracking fields do not carry over into the world.
func releasedBeeData(data map[string]any, pos world.Pos, ticks int32) map[string]any {
	fields := make(map[string]any, len(data))
	for k, v := range data {
		switch k {
		case "id", "Air", "drop_chances", "equipment", "Brain",
			"CanPickUpLoot", "DeathTime", "fall_distance", "FallFlying", "Fire", "HurtTime",
			"LeftHanded", "Motion", "NoGravity", "OnGround", "PortalCooldown",
			"Pos", "Rotation", "sleeping_pos", "CannotEnterHiveTicks",
			"TicksSincePollination", "CropsGrownSincePollination", "hive_pos",
			"Passengers", "leash", "UUID":
			continue
		}
		fields[k] = cloneNBTValue(v)
	}
	fields["NoGravity"] = int8(1)
	fields["hive_pos"] = []int32{int32(pos.X), int32(pos.Y), int32(pos.Z)}
	age := nbtNumberOr(fields["Age"], 0)
	if !nbtTruth(fields["AgeLocked"]) {
		if age < 0 {
			age = min(int32(0), age+ticks)
		} else if age > 0 {
			age = max(int32(0), age-ticks)
		}
	}
	fields["Age"] = age
	fields["InLove"] = max(int32(0), animalLoveTime(fields["InLove"])-ticks)
	return fields
}

func (s *Server) tryHiveRelease(d *dimension, pos world.Pos, state world.Block, g *genericBlockEntity, record map[string]any, status beeReleaseStatus) *Entity {
	data, _ := record["entity_data"].(map[string]any)
	if data["id"] != "minecraft:bee" {
		return nil
	}
	if status != beeReleaseEmergency && s.beeStayInHive(d) {
		return nil
	}
	facing, _ := world.StateProperty(state, "facing")
	step := beeFacingSteps[facing]
	front := world.Pos{X: pos.X + step[0], Y: pos.Y, Z: pos.Z + step[1]}
	blocked := len(measuredCollisionShapeAt(d.w.GetBlock(front), front)) != 0
	if status != beeReleaseEmergency && blocked {
		return nil
	}
	fields := releasedBeeData(data, pos, nbtNumberOr(record["ticks_in_hive"], 0))
	width, height := float64(float32(0.55)), 0.5
	if fields["Age"].(int32) < 0 {
		width /= 2
		height /= 2
	}
	dist := 0.55 + width/2
	if blocked {
		dist = 0
	}
	x, y, z := float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5
	e, ok := s.summonMobRaw(d, "bee", x+dist*float64(step[0]), y-height/2, z+dist*float64(step[1]), false, false)
	if !ok {
		return nil
	}
	if g != nil {
		g.hiveKeys.forget(data)
	}
	s.applyEntitySave(e, fields)
	e.Stung = nbtTruth(data["HasStung"])
	e.HasNectar = nbtTruth(data["HasNectar"])
	if !e.BeeFlowerPosSet && g != nil {
		if flower, ok := g.fields["flower_pos"].([]int32); ok && len(flower) == 3 && float32(s.rng.next()>>40)*(1.0/(1<<24)) < 0.9 {
			e.BeeFlowerPos, e.BeeFlowerPosSet = [3]int32(flower), true
		}
	}
	if status == beeReleaseTimed && e.HasNectar {
		e.HasNectar = false
		s.addHiveHoney(d, pos, state)
	}
	if snd, ok := soundEventIDs["block.beehive.exit"]; ok {
		s.playSoundSrc(d.name, x, y, z, snd, 4, 1.0, 1.0, nil)
	}
	s.emitGameEvent(d, "block_change", x, y, z, nil, bstate(state))
	s.broadcastFreshMob(e)
	return e
}

func (s *Server) addHiveHoney(d *dimension, pos world.Pos, state world.Block) {
	level, _ := world.StateProperty(state, "honey_level")
	n, err := strconv.Atoi(level)
	if err != nil || n >= 5 {
		return
	}
	n++
	if s.rng.intn(100) == 0 && n < 5 {
		n++
	}
	if next, ok := world.WithProperty(state, "honey_level", strconv.Itoa(n)); ok {
		s.rsWriteBlock(d, pos, next, state, nil)
	}
}
