package server

import (
	"math"
	"math/rand"

	"mc-go/internal/world"
)

// Stand hits have three separate outcomes. A command can report a hit,
// change the stand, or remove it, independently of health loss.
func (s *Server) hurtArmorStand(id int32, kind string, info *damageInfo) mobHurtResult {
	ignored := mobHurtResult{graced: true}
	e, ok := s.entities.GetPtr(id)
	if !ok || e.Dying {
		return ignored
	}
	// Command sources distinguish the responsible entity from the projectile.
	var source int32
	if info != nil {
		source = info.cause
		if source == 0 {
			source = info.direct
		}
	}
	attacker := s.sessionByEntityID(source)
	if source != 0 && attacker == nil && !s.gameRuleBool("minecraft:mob_griefing") {
		if entity, exists := s.entities.Get(source); exists && entity.Living {
			name, _ := EntityTypeName(entity.Type)
			if !nonMobLiving[name] {
				return ignored
			}
		}
	}
	if damageTypeBypassesInvulnerability(kind) {
		s.removeArmorStand(e)
		ignored.died = true
		return ignored
	}
	if e.ArmorStandMarker || e.livingFlags&0x20 != 0 {
		return ignored
	}
	switch kind {
	case "in_fire", "campfire", "on_fire":
		ignored.died = s.burnArmorStand(e, kind)
		return ignored
	case "explosion", "player_explosion", "fireworks", "bad_respawn_point":
		s.breakArmorStand(e, standEquipmentOnly)
		ignored.died = true
		return ignored
	case "arrow", "fireball", "trident", "wind_charge", "wither_skull", "player_attack", "spear", "mace_smash":
	default:
		return ignored
	}
	creative := false
	if attacker != nil {
		switch attacker.mode() {
		case GameModeAdventure, GameModeSpectator:
			return ignored
		case GameModeCreative:
			creative = true
		}
	}
	// The five-tick window uses world age, including its initial zero.
	if !creative && (kind == "player_attack" || kind == "spear" || kind == "mace_smash") {
		if now := s.gameTime(); now-e.standLastHit > 5 {
			e.standLastHit = now
			s.broadcastEntityEvent(e.ID, 32)
			if d := s.dims[e.Dim]; d != nil {
				s.emitGameEvent(d, "entity_damage", e.X, e.Y, e.Z, attacker, "")
			}
			return mobHurtResult{accepted: true}
		}
	}
	result := standRecovered
	if creative {
		result = standCreative
	}
	s.breakArmorStand(e, result)
	return mobHurtResult{accepted: true, died: true}
}

type standBreak byte

const (
	standEquipmentOnly standBreak = iota
	standRecovered
	standCreative
)

// A recoverable stand drops first at the base. Worn items scatter
// one block higher, after the sound. Explosions and fire leave only
// the equipment. Creative breaks leave neither.
func (s *Server) breakArmorStand(e *Entity, how standBreak) {
	drops := how != standCreative && s.gameRuleBool("minecraft:block_drops")
	pos := world.Pos{X: int(math.Floor(e.X)), Y: int(math.Floor(e.Y)), Z: int(math.Floor(e.Z))}
	drop := func(stack ItemStack) {
		if item := newBlockItemDrop(e.Dim, pos, stack); item != nil {
			item.Yaw = rand.Float32() * 360
			s.spawnTrackedItem(item)
		}
	}
	if how == standRecovered && drops {
		id, _ := world.ItemID("armor_stand")
		drop(ItemStack{ID: id, Count: 1, Name: e.CustomName, NameComp: e.CustomNameComp})
	}
	s.playSoundSrc(e.Dim, e.X, e.Y, e.Z, soundEventIDs["entity.armor_stand.break"], 6, 1, 1, nil)
	if drops {
		pos.Y++
		for _, slot := range armorStandEquipAll(e) {
			if slot.stack.enchLevel("vanishing_curse") == 0 {
				drop(slot.stack)
			}
		}
	}
	if d := s.dims[e.Dim]; how != standEquipmentOnly && d != nil {
		block, _ := world.BlockStateOf("oak_planks", nil)
		size := entityBBDims(e)
		width, height := float32(size[0]), float32(size[1])
		s.sendBlockParticles(d, block, [3]float64{e.X, e.Y + float64(float64(height)*(2.0/3)), e.Z}, [3]float32{width / 4, height / 4, width / 4}, .05, 10)
	}
	s.removeArmorStand(e)
}

func (s *Server) removeArmorStand(e *Entity) {
	s.mobRemovedPassengerCleanup(e)
	if s.entities.Remove(e.ID) {
		s.broadcastEntityRemoveIn(e.Dim, nil, []int32{e.ID})
		if d := s.dims[e.Dim]; d != nil {
			s.emitGameEvent(d, "entity_die", e.X, e.Y, e.Z, nil, "")
		}
	}
}
