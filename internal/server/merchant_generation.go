package server

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"mc-go/internal/data"
	"mc-go/internal/world"
	"mc-go/internal/worldgen"
)

// Merchant pools use separate, saved random streams. Keep a local copy
// during selection so an unsupported item modifier cannot consume draws
// or leave a partially initialized merchant.
func (s *Server) generateMerchantOffers(e *Entity, kind string) ([]merchantOffer, bool) {
	var keys []string
	if kind == "wandering_trader" {
		keys = []string{"wandering_trader/buying", "wandering_trader/uncommon", "wandering_trader/common"}
	} else {
		job := villagerProfessionNames[e.VillagerProfID]
		keys = []string{fmt.Sprintf("%s/level_%d", job, e.VillagerLevel)}
	}
	result := []merchantOffer{}
	targets := merchantMaps{dim: s.dims[e.Dim]}
	streams := make(map[string]*worldgen.Xoroshiro, len(keys))
	for _, key := range keys {
		pool, ok := data.TradeSets[key]
		if !ok {
			continue
		}
		rng := streams[pool.Sequence]
		if rng == nil {
			initial := *s.randomSequence(pool.Sequence)
			rng = &initial
			streams[pool.Sequence] = rng
		}
		offers, ok := s.drawMerchantOffers(e, pool, rng, &targets)
		if !ok {
			return nil, false
		}
		result = append(result, offers...)
	}
	if !targets.publish(&s.maps, result, s.gameTime()) {
		return nil, false
	}
	for id, stream := range streams {
		s.commitRandomSequence(id, stream)
	}
	return result, true
}

func (s *Server) drawMerchantOffers(e *Entity, pool data.TradeSet, rng *worldgen.Xoroshiro, targets *merchantMaps) ([]merchantOffer, bool) {
	choices := slices.Clone(pool.Trades)
	definitions := data.VillagerTrades()
	offers := make([]merchantOffer, 0, pool.Amount)
	for len(choices) > 0 && len(offers) < pool.Amount {
		// Each attempt removes one candidate even if the region does
		// not match. Selecting the only remaining entry still draws.
		i := int(rng.NextIntN(int32(len(choices))))
		row := definitions[choices[i]]
		choices = slices.Delete(choices, i, i+1)
		if !merchantRegionMatches(e, row["merchant_predicate"]) {
			continue
		}
		o, ok := s.makeMerchantOffer(e, row, rng, targets)
		if !ok {
			return nil, false
		}
		// A discard filter rejects only this candidate.
		if !o.sell.Empty() {
			offers = append(offers, o)
		}
	}
	return offers, true
}

func merchantRegionMatches(e *Entity, rule any) bool {
	if rule == nil {
		return true
	}
	condition, _ := rule.(map[string]any)
	test, _ := condition["predicate"].(map[string]any)
	predicates, _ := test["minecraft:predicates"].(map[string]any)
	match := func(value any) bool {
		region, _ := value.(string)
		id, ok := VillagerTypeID(strings.TrimPrefix(region, "minecraft:"))
		return ok && id == e.VillagerTypeID
	}
	filter := predicates["minecraft:villager/variant"]
	if options, ok := filter.([]any); ok {
		return slices.ContainsFunc(options, match)
	}
	return match(filter)
}

func merchantItemSpec(raw any) (ItemStack, bool) {
	def, _ := raw.(map[string]any)
	name, _ := def["id"].(string)
	id, ok := world.ItemID(strings.TrimPrefix(name, "minecraft:"))
	if !ok {
		return ItemStack{}, false
	}
	item := ItemStack{ID: id, Count: nbtNumberOr(def["count"], 1)}
	if def["components"] != nil {
		// The built-in trader's water bottle has an exact potion predicate.
		components, _ := def["components"].(map[string]any)
		contents, _ := components["minecraft:potion_contents"].(map[string]any)
		potion, _ := contents["potion"].(string)
		if len(components) != 1 || len(contents) != 1 || potion == "" {
			return ItemStack{}, false
		}
		item.Potion = strings.TrimPrefix(potion, "minecraft:")
	}
	return item, true
}

func (s *Server) makeMerchantOffer(e *Entity, row map[string]any, rng *worldgen.Xoroshiro, targets *merchantMaps) (merchantOffer, bool) {
	discount, _ := row["reputation_discount"].(float64)
	o := merchantOffer{rewardExp: true, maxUses: nbtNumberOr(row["max_uses"], 4), xp: nbtNumberOr(row["xp"], 1), priceMul: float32(discount)}
	var ok bool
	if o.buy, ok = merchantItemSpec(row["wants"]); !ok {
		return o, false
	}
	if row["additional_wants"] != nil {
		if o.buyB, ok = merchantItemSpec(row["additional_wants"]); !ok {
			return o, false
		}
	}
	if o.sell, ok = merchantItemSpec(row["gives"]); !ok {
		return o, false
	}
	var target worldgen.StructureLocation
	modifiers, _ := row["given_item_modifiers"].([]any)
	for _, modifier := range modifiers {
		fn, _ := modifier.(map[string]any)
		switch fn["function"] {
		case "minecraft:set_stew_effect":
			effects, _ := fn["effects"].([]any)
			if len(effects) == 0 {
				return o, false
			}
			entry, _ := effects[rng.NextIntN(int32(len(effects)))].(map[string]any)
			id, _ := entry["type"].(string)
			ticks := nbtNumberOr(entry["duration"], 0)
			if id != "minecraft:saturation" {
				ticks *= 20
			}
			o.sell.StewEffects = strings.TrimPrefix(id, "minecraft:") + ":" + strconv.Itoa(int(ticks))
		case "minecraft:set_potion":
			name, _ := fn["id"].(string)
			o.sell.Potion = strings.TrimPrefix(name, "minecraft:")
		case "minecraft:set_random_dyes":
			merchantDye(&o.sell, rng)
		case "minecraft:set_random_potion":
			if fn["options"] != "#minecraft:tradeable" {
				return o, false
			}
			o.sell.Potion = data.TradeablePotions[rng.NextIntN(int32(len(data.TradeablePotions)))]
		case "minecraft:enchant_with_levels":
			if fn["options"] != "#minecraft:on_traded_equipment" || fn["include_additional_cost_component"] != true {
				return o, false
			}
			levels, _ := fn["levels"].(map[string]any)
			low, high := nbtNumberOr(levels["min"], 0), nbtNumberOr(levels["max"], 0)
			if levels["type"] != "minecraft:uniform" || low < 1 || high < low {
				return o, false
			}
			merchantEnchantEquipment(&o, rng, low, high)
		case "minecraft:enchant_randomly":
			if fn["options"] != "#minecraft:tradeable" || fn["only_compatible"] != false || fn["include_additional_cost_component"] != true || row["double_trade_price_enchantments"] != "#minecraft:double_trade_price" {
				return o, false
			}
			merchantEnchantBook(&o, rng)
		case "minecraft:exploration_map":
			if o.sell.ID != world.ItemIDs["map"] || target.Name != "" {
				return o, false
			}
			o.sell, target, ok = targets.prepare(e, fn)
			if !ok {
				return o, false
			}
			if o.sell.Empty() {
				return merchantOffer{}, true
			}
		case "minecraft:set_name":
			name, valid := mapTranslation(fn["name"])
			if !valid || fn["target"] != "item_name" || target.Name == "" {
				return o, false
			}
			o.sell.MapPatch.Translation = name
		case "minecraft:filtered":
			matched, supported := merchantResultFilter(o.sell, fn)
			if !supported {
				return o, false
			}
			if !matched {
				return merchantOffer{}, true
			}
		default:
			return o, false
		}
	}
	if target.Name != "" {
		targets.targets = append(targets.targets, target)
		targets.used[target] = true
	}
	return o, true
}
