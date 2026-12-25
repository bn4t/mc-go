package server

import "mc-go/internal/world"

const mobDefaultDropChance = .085

// Drop chances are nonnegative floats. A bad entry does not discard
// valid neighbors. A live reload replaces the previous set of overrides.
func loadMobDropChances(e *Entity, v any) {
	e.DropChances = nil
	raw, ok := v.(map[string]any)
	if !ok || !e.Living {
		return
	}
	name, _ := EntityTypeName(e.Type)
	if nonMobLiving[name] {
		return
	}
	for _, slot := range equipSlotNames {
		chance, ok := nbtFloat(raw[slot])
		if ok && chance >= 0 && chance != mobDefaultDropChance {
			if e.DropChances == nil {
				e.DropChances = make(map[string]float64)
			}
			e.DropChances[slot] = float64(chance)
		}
	}
}

func savedDropChances(e *Entity) map[string]any {
	if len(e.DropChances) == 0 {
		return nil
	}
	out := make(map[string]any, len(e.DropChances))
	for _, slot := range equipSlotNames {
		if value, ok := e.DropChances[slot]; ok && float32(value) != mobDefaultDropChance {
			out[slot] = float32(value)
		}
	}
	return out
}

func mobDropChance(e *Entity, slot string) float64 {
	if chance, ok := e.DropChances[slot]; ok {
		return chance
	}
	return float64(float32(mobDefaultDropChance))
}

func (e *Entity) setGuaranteedDrop(slot string) {
	if e.DropChances == nil {
		e.DropChances = make(map[string]float64)
	}
	e.DropChances[slot] = 2
}

// The guarantee belongs to the act of equipping a captain. A raw
// PatrolLeader flag does not force a chance after a load or an edit.
func equipPatrolBanner(e *Entity) {
	if wb, ok := world.ItemID("white_banner"); ok {
		if e.Equips == nil {
			e.Equips = map[int32]ItemStack{}
		}
		e.Equips[equipHelmet] = ItemStack{ID: wb, Count: 1, Ominous: true}
		e.setGuaranteedDrop("head")
	}
}
