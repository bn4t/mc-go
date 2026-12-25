package server

import (
	"slices"
	"strconv"

	"mc-go/internal/data"
	"mc-go/internal/worldgen"
)

// The leatherworker tables use one guaranteed dye plus two independent
// chances. The count is fixed before choosing any colors.
func merchantDye(it *ItemStack, rng *worldgen.Xoroshiro) {
	n := 1
	for range 2 {
		if rng.NextFloat() < 0.75 {
			n++
		}
	}
	var colors [3]int32
	for i := 0; i < n; i++ {
		colors[i] = rng.NextIntN(16)
	}
	it.DyedColor = applyDyeMix(0, false, colors[:n])
	it.DyedColorZero = it.DyedColor == 0
}

type tradeEnchantRandom struct{ *worldgen.Xoroshiro }

func (r tradeEnchantRandom) nextIntN(n int32) int32 { return r.NextIntN(n) }
func (r tradeEnchantRandom) nextFloat() float32     { return r.NextFloat() }

func merchantEnchantEquipment(o *merchantOffer, rng *worldgen.Xoroshiro, low, high int32) {
	level := mthNextInt(rng, low, high)
	list := selectEnchantment(tradeEnchantRandom{rng}, o.sell, int(level))
	o.sell = enchantApply(o.sell, list)
	o.buy.Count = min(maxStackOfID(o.buy.ID), o.buy.Count+level)
}

func merchantEnchantBook(o *merchantOffer, rng *worldgen.Xoroshiro) {
	options := data.TradeableEnchantments
	key := options[rng.NextIntN(int32(len(options)))]
	level := mthNextInt(rng, 1, int32(data.Enchantments[key].MaxLevel))
	o.sell.StoredEnch = key + ":" + strconv.Itoa(int(level))
	cost := 2 + rng.NextIntN(5+10*level) + 3*level
	if slices.Contains(data.DoubleTradePriceEnchantments, key) {
		cost *= 2
	}
	o.buy.Count = min(maxStackOfID(o.buy.ID), o.buy.Count+cost)
}

// The built-in filters test for one component on a specific item. A
// failed match discards this candidate. Unknown filters must not silently
// turn an unsupported modifier into a different offer.
func merchantResultFilter(it ItemStack, fn map[string]any) (matched, supported bool) {
	fail, _ := fn["on_fail"].(map[string]any)
	filter, _ := fn["item_filter"].(map[string]any)
	predicates, _ := filter["predicates"].(map[string]any)
	if fail["function"] != "minecraft:discard" || len(fail) != 1 || len(filter) != 2 || len(predicates) != 1 {
		return false, false
	}
	name, ok := itemNameOf(it.ID)
	if !ok || filter["items"] != "minecraft:"+name {
		return false, true
	}
	for key, rule := range predicates {
		switch key {
		case "minecraft:enchantments", "minecraft:stored_enchantments":
			rules, _ := rule.([]any)
			if len(rules) != 1 {
				return false, false
			}
			entry, ok := rules[0].(map[string]any)
			if !ok || len(entry) != 0 {
				return false, false
			}
			if key == "minecraft:stored_enchantments" {
				return it.StoredEnch != "", true
			}
			return it.Ench != "", true
		case "minecraft:map_id":
			entry, ok := rule.(map[string]any)
			return it.MapID > 0, ok && len(entry) == 0
		case "minecraft:dyed_color":
			entry, ok := rule.(map[string]any)
			return it.hasDyedColor(), ok && len(entry) == 0
		}
	}
	return false, false
}
