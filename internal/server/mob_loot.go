package server

import (
	"math"
	"slices"
	"strings"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

// The player credit timer is independent of the last source of damage.
// A projectile also has a direct entity distinct from the responsible
// attacker. Keep both identities while rolling the entity table.
type mobLootContext struct {
	victim                             *Entity
	byPlayer, smelt                    bool
	looting                            int32
	attacker, variant, direct, vehicle string
}

func (s *Server) rollMobLoot(e *Entity, name string, byPlayer bool, looting int32, smelts bool) []ItemStack {
	table := data.LootTables()["entities/"+name]
	id, rng := s.namedLootTrial(table)
	if rng == nil {
		return nil
	}
	m := mobLootContext{victim: e, byPlayer: byPlayer, looting: looting, smelt: smelts}
	if e.LastDamageCause != 0 {
		if a, ok := s.entities.GetPtr(e.LastDamageCause); ok {
			m.attacker, _ = EntityTypeName(a.Type)
			m.variant = a.VariantName
			if m.attacker != "player" {
				m.looting = a.Equips[equipMainHand].enchLevel("looting")
			}
		}
	}
	if e.Riding != 0 {
		if mount, ok := s.entities.GetPtr(e.Riding); ok {
			m.vehicle, _ = EntityTypeName(mount.Type)
		}
	}
	if e.LastDamageDirect != 0 {
		if direct, ok := s.entities.GetPtr(e.LastDamageDirect); ok {
			m.direct, _ = EntityTypeName(direct.Type)
			if m.direct != "player" {
				m.smelt = direct.Equips[equipMainHand].enchLevel("fire_aspect") > 0
			}
		}
	}
	ctx := lootFillCtx{r: rng, mob: &m}
	items, ok := ctx.roll(table, "")
	if !ok {
		return nil
	}
	s.commitRandomSequence(id, rng)
	return items
}

func lootObject(value any) map[string]any {
	m, _ := value.(map[string]any)
	return m
}

func lootShortName(value any) string {
	s, _ := value.(string)
	return strings.TrimPrefix(s, "minecraft:")
}

// A failed test excludes a pool or entry. An unsupported test rejects
// the trial and leaves the named sequence untouched.
func (c *lootFillCtx) mobConditions(conditions any) (bool, bool) {
	if conditions == nil {
		return true, true
	}
	list, ok := conditions.([]any)
	if !ok {
		return false, false
	}
	for _, test := range list {
		match, ok := c.mobCondition(lootObject(test))
		if !ok || !match {
			return false, ok
		}
	}
	return true, true
}

func (c *lootFillCtx) mobCondition(test map[string]any) (bool, bool) {
	m := c.mob
	p := lootObject(test["predicate"])
	switch test["condition"] {
	case "minecraft:killed_by_player":
		return m.byPlayer, true
	case "minecraft:random_chance":
		chance, ok := test["chance"].(float64)
		return ok && c.r.NextFloat() < float32(chance), ok
	case "minecraft:random_chance_with_enchanted_bonus":
		chance, ok := test["unenchanted_chance"].(float64)
		if !ok || test["enchantment"] != "minecraft:looting" {
			return false, false
		}
		threshold := float32(chance)
		if m.looting > 0 {
			f := lootObject(test["enchanted_chance"])
			base, b := f["base"].(float64)
			step, s := f["per_level_above_first"].(float64)
			if !b || !s || f["type"] != "minecraft:linear" {
				return false, false
			}
			threshold = float32(base) + float32(float32(m.looting-1)*float32(step))
		}
		return c.r.NextFloat() < threshold, true
	case "minecraft:any_of":
		for _, term := range asList(test["terms"]) {
			match, ok := c.mobCondition(lootObject(term))
			if !ok || match {
				return match, ok
			}
		}
		return false, true
	case "minecraft:inverted":
		match, ok := c.mobCondition(lootObject(test["term"]))
		return !match, ok
	case "minecraft:entity_properties":
		switch test["entity"] {
		case "this":
			return m.matchesVictim(p)
		case "direct_attacker":
			// The only such equipment test in the bundled entity tables is
			// the main-hand #smelts_loot check on furnace_smelt.
			hand := lootObject(lootObject(p["minecraft:equipment"])["mainhand"])
			ench := asList(lootObject(hand["predicates"])["minecraft:enchantments"])
			return m.smelt, len(ench) == 1 && lootObject(ench[0])["enchantments"] == "#minecraft:smelts_loot"
		case "attacker":
			name, ok := p["minecraft:entity_type"].(string)
			if !ok {
				return false, false
			}
			if tag, found := strings.CutPrefix(name, "#minecraft:"); found {
				group, exists := data.EntityTypeTags[tag]
				return slices.Contains(group, m.attacker), exists
			}
			return m.attacker == lootShortName(name), true
		}
	case "minecraft:damage_source_properties":
		return m.matchesDamage(p)
	}
	return false, false
}

func (m *mobLootContext) matchesVictim(p map[string]any) (bool, bool) {
	e := m.victim
	for key, value := range p {
		want := lootObject(value)
		switch key {
		case "minecraft:vehicle":
			if lootShortName(want["minecraft:entity_type"]) != m.vehicle {
				return false, true
			}
		case "minecraft:flags":
			for flag, on := range want {
				switch flag {
				case "is_on_fire":
					if on != (e.FireTicks > 0) {
						return false, true
					}
				case "is_baby":
					if on != e.Baby {
						return false, true
					}
				default:
					return false, false
				}
			}
		case "minecraft:components":
			if want["minecraft:sheep/color"] != loomDyeNames[e.Color&15] {
				return false, true
			}
		case "minecraft:type_specific/sheep":
			if want["sheared"] != e.Sheared {
				return false, true
			}
		case "minecraft:type_specific/raider":
			if want["is_captain"] != mobIsCaptain(e) {
				return false, true
			}
		case "minecraft:type_specific/cube_mob":
			size := cubeSizeOf(e)
			if exact, ok := want["size"].(float64); ok {
				if size != int32(exact) {
					return false, true
				}
			} else {
				lower, ok := lootObject(want["size"])["min"].(float64)
				if !ok {
					return false, false
				}
				if size < int32(lower) {
					return false, true
				}
			}
		default:
			return false, false
		}
	}
	return true, true
}

func (m *mobLootContext) matchesDamage(p map[string]any) (bool, bool) {
	for field, value := range p {
		switch field {
		case "source_entity":
			source := lootObject(value)
			if m.attacker != lootShortName(source["minecraft:entity_type"]) {
				return false, true
			}
			if components := lootObject(source["minecraft:components"]); components != nil && lootShortName(components["minecraft:frog/variant"]) != m.variant {
				return false, true
			}
		case "direct_entity":
			if lootShortName(lootObject(value)["minecraft:entity_type"]) != m.direct {
				return false, true
			}
		case "tags":
			for _, v := range asList(value) {
				tag := lootObject(v)
				var match bool
				switch tag["id"] {
				case "minecraft:is_projectile":
					match = enderProjectileSource[m.victim.LastDamageType]
				case "minecraft:is_lightning":
					match = m.victim.LastDamageType == "lightning_bolt"
				default:
					return false, false
				}
				if tag["expected"] != match {
					return false, true
				}
			}
		default:
			return false, false
		}
	}
	return true, true
}

func (c *lootFillCtx) mobFunction(st *ItemStack, f map[string]any) bool {
	switch f["function"] {
	case "minecraft:enchanted_count_increase":
		if f["enchantment"] != "minecraft:looting" {
			return false
		}
		if c.mob.looting <= 0 {
			return true
		}
		bonus, ok := c.numFloat(f["count"])
		if !ok {
			return false
		}
		st.Count = max(st.Count, 0) + int32(math.Floor(float64(bonus*float32(c.mob.looting))+.5))
		if limit, ok := f["limit"].(float64); ok && limit > 0 {
			st.Count = min(st.Count, int32(limit))
		}
	case "minecraft:furnace_smelt":
		item, _ := world.ItemName(st.ID)
		if recipe, ok := cookFor(menuFurnace, item); ok {
			result, ok := world.ItemID(recipe.result)
			if !ok {
				return false
			}
			st.ID = result
		}
	case "minecraft:set_potion":
		st.Potion = lootShortName(f["id"])
	case "minecraft:set_ominous_bottle_amplifier":
		n, ok := c.numInt(f["amplifier"])
		if !ok {
			return false
		}
		st.BottleAmpSet = true
		st.BottleAmp = n
	default:
		return false
	}
	return true
}

// The children of the sheep's alternatives entry are tried in order.
// They are mutually exclusive and never roll a second weight choice.
func (c *lootFillCtx) mobEntry(e map[string]any) (map[string]any, bool) {
	match, ok := c.mobConditions(e["conditions"])
	if !ok || !match {
		return nil, ok
	}
	switch e["type"] {
	case "minecraft:item", "minecraft:empty", "minecraft:loot_table", "minecraft:tag":
		return e, true
	case "minecraft:alternatives":
		for _, raw := range asList(e["children"]) {
			child := lootObject(raw)
			if child["type"] != "minecraft:loot_table" {
				return nil, false
			}
			match, ok := c.mobConditions(child["conditions"])
			if !ok {
				return nil, false
			}
			if match {
				return child, true
			}
		}
		return nil, true
	}
	return nil, false
}
