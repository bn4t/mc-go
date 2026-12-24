package server

import (
	"math"

	"mc-go/internal/world"
)

func armorStandFireSource(e *Entity, kind string) bool {
	return e.Type == mustEntityType("armor_stand") && (kind == "on_fire" || kind == "campfire" || kind == "in_fire")
}

// Armor stands handle ongoing fire without hurt feedback or an immunity
// window. A surviving stand changes its tracked health. A broken stand
// leaves no dying body, even for the frame in which it broke.
func (s *Server) burnArmorStand(id int32, kind string) bool {
	// Attack and entity callbacks can pass a snapshot. Mutate the managed
	// stand, releasing the entity lock before broadcasting or making drops.
	m := s.entities
	m.mu.Lock()
	e := m.byID[id]
	if e == nil || e.Dying || e.ArmorStandMarker || e.livingFlags&0x20 != 0 {
		m.mu.Unlock()
		return false
	}
	amount := float32(4)
	if kind != "on_fire" {
		if e.FireTicks <= 0 {
			e.FireTicks = 100
			m.mu.Unlock()
			return false
		}
		amount = .15
	}
	if hp := e.Health - amount; hp > .5 {
		e.Health = hp
		e.MetaDirty = true
		m.mu.Unlock()
		return false
	}
	m.mu.Unlock()
	s.playSoundSrc(e.Dim, e.X, e.Y, e.Z, soundEventIDs["entity.armor_stand.break"], 6, 1, 1, nil)
	if s.gameRuleBool("minecraft:block_drops") {
		above := world.Pos{X: int(math.Floor(e.X)), Y: int(math.Floor(e.Y)) + 1, Z: int(math.Floor(e.Z))}
		for _, slot := range armorStandEquipAll(e) {
			s.spawnItemDrop(e.Dim, above, slot.stack)
		}
	}
	s.mobRemovedPassengerCleanup(e)
	s.entities.Remove(e.ID)
	s.broadcastEntityRemoveIn(e.Dim, nil, []int32{e.ID})
	return true
}
