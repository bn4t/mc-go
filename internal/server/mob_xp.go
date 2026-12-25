package server

import (
	"math"
	"math/rand"
)

// The player credit window and mob_drops apply to ordinary mob deaths.
// Item drops have already been rolled. Only gear still on the victim can
// contribute to the reward. Its draws are independent of the loot
// table's named random sequence.
func mobDeathExperience(e *Entity, name string, roll func(int32) int32) int32 {
	if e.Baby && name != "hoglin" && !isBabyTypes[name] {
		return 0
	}
	// These classes supply their own reward without the equipment bonus.
	switch name {
	case "hoglin":
		if e.Baby {
			return 3
		}
		return 5
	case "piglin":
		return 5
	case "chicken":
		if e.ChickenJockey {
			return 10
		}
	case "tadpole":
		return 0
	case "sulfur_cube":
		return 1 + roll(2)
	}
	if animalTypes[name] || abstractFishTypes[name] || name == "squid" || name == "glow_squid" || name == "dolphin" {
		return 1 + roll(3)
	}

	var points int32
	switch name {
	case "endermite", "vex":
		points = 3
	case "slime", "magma_cube":
		points = cubeSizeOf(e)
	case "zombie", "zombie_villager", "drowned", "husk", "zombified_piglin":
		points = 5
		if e.Baby {
			points = 12
		}
	case "bogged", "cave_spider", "creeper", "enderman", "ghast", "giant", "illusioner", "parched",
		"phantom", "pillager", "shulker", "silverfish", "skeleton", "spider", "stray", "vindicator",
		"warden", "witch", "wither_skeleton", "zoglin":
		points = 5
	case "blaze", "breeze", "elder_guardian", "evoker", "guardian":
		points = 10
	case "piglin_brute", "ravager":
		points = 20
	case "wither":
		points = 50
	default:
		return 0
	}

	for _, slot := range equipDropSlots {
		if !e.Equips[slot.slot].Empty() && mobDropChance(e, slot.name) <= 1 {
			points += 1 + roll(3)
		}
	}
	if !e.BodyItem.Empty() && mobDropChance(e, "body") <= 1 {
		points += 1 + roll(3)
	}
	return points
}

// Each denomination gets a fresh 1-in-40 ID residue. A matching orb
// absorbs one additional payout and becomes young again. Its displayed
// value and entity ID don't change.
func (s *Server) awardExperience(dim string, x, y, z float64, amount int32) {
	for amount > 0 {
		value := orbValueFor(amount)
		if !s.entities.mergeAwardedOrb(dim, x, y, z, value, rand.Int31n(40)) {
			s.spawnXPOrb(dim, x, y, z, value)
		}
		amount -= value
	}
}

func (m *Manager) mergeAwardedOrb(dim string, x, y, z float64, value, bucket int32) bool {
	orb := mustEntityType("experience_orb")
	m.mu.Lock()
	defer m.mu.Unlock()
	var chosen *Entity
	for _, e := range m.byID {
		if e.Type != orb || e.Dim != dim || e.OrbValue != value || (e.ID-bucket)%40 != 0 {
			continue
		}
		// The one-block search box intersects an orb of width and height
		// 0.5. Its Y coordinate is the bottom of the orb.
		if math.Abs(e.X-x) >= .75 || math.Abs(e.Z-z) >= .75 || e.Y <= y-1 || e.Y >= y+.5 {
			continue
		}
		if chosen == nil || e.ID < chosen.ID {
			chosen = e
		}
	}
	if chosen == nil {
		return false
	}
	chosen.OrbCount++
	chosen.ItemAge = 0
	return true
}

// orbValueFor is ExperienceOrb.getExperienceValue.
func orbValueFor(v int32) int32 {
	for _, t := range []int32{2477, 1237, 617, 307, 149, 73, 37, 17, 7, 3} {
		if v >= t {
			return t
		}
	}
	return 1
}
