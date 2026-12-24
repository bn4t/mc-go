package server

import (
	"strings"

	"mc-go/internal/nbt"
)

// Trader recipes belong to the entity, including uses and price adjustments.
// A missing Offers field and an explicitly empty list are distinct on disk.
func readMerchantRecipes(value any) []merchantOffer {
	data, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	recipes, _ := data["Recipes"].(nbt.List)
	offers := make([]merchantOffer, 0, len(recipes.Items))
	for _, raw := range recipes.Items {
		entry, _ := raw.(map[string]any)
		// Never silently relax a payment predicate or replace a result
		// with a stripped stack when writing a native world back out.
		unsupported := false
		stack := func(field string) ItemStack {
			tag, _ := entry[field].(map[string]any)
			it := itemFromNBT(tag)
			if components, ok := tag["components"].(map[string]any); ok {
				encoded := itemComponentsNBT(it)
				for key := range components {
					if !strings.Contains(key, ":") {
						key = "minecraft:" + key
					}
					if _, ok := encoded[key]; !ok {
						unsupported = true
					}
				}
			}
			if it.Count < 1 || (field == "sell" && it.Count > 99) {
				it.Count = 1
			}
			if it.Empty() {
				return ItemStack{}
			}
			return it
		}
		offer := merchantOffer{
			buy: stack("buy"), buyB: stack("buyB"), sell: stack("sell"),
			uses: nbtNumberOr(entry["uses"], 0), maxUses: nbtNumberOr(entry["maxUses"], 4),
			xp: nbtNumberOr(entry["xp"], 1), rewardExp: true,
			specialPriceDiff: nbtNumberOr(entry["specialPrice"], 0),
			demand:           nbtNumberOr(entry["demand"], 0),
		}
		if v, present := entry["rewardExp"]; present {
			offer.rewardExp = nbtTruth(v)
		}
		offer.priceMul, _ = nbtFloat(entry["priceMultiplier"])
		if offer.buy.Empty() || offer.sell.Empty() {
			continue
		}
		if unsupported {
			offer.unmodeled = cloneNBTValue(entry).(map[string]any)
		}
		offers = append(offers, offer)
	}
	return offers
}

func merchantRecipeNBT(offers []merchantOffer) map[string]any {
	if len(offers) == 0 {
		return map[string]any{}
	}
	recipes := nbt.List{Elem: nbt.TagCompound, Items: make([]any, len(offers))}
	for i, o := range offers {
		if o.unmodeled != nil {
			recipes.Items[i] = cloneNBTValue(o.unmodeled)
			continue
		}
		row := map[string]any{"buy": itemNBT(o.buy), "sell": itemNBT(o.sell)}
		if !o.buyB.Empty() {
			row["buyB"] = itemNBT(o.buyB)
		}
		if o.uses != 0 {
			row["uses"] = o.uses
		}
		if o.maxUses != 4 {
			row["maxUses"] = o.maxUses
		}
		if o.xp != 1 {
			row["xp"] = o.xp
		}
		if !o.rewardExp {
			row["rewardExp"] = int8(0)
		}
		if o.specialPriceDiff != 0 {
			row["specialPrice"] = o.specialPriceDiff
		}
		if o.priceMul != 0 {
			row["priceMultiplier"] = o.priceMul
		}
		if o.demand != 0 {
			row["demand"] = o.demand
		}
		recipes.Items[i] = row
	}
	return map[string]any{"Recipes": recipes}
}

func loadMerchant(e *Entity, name string, field animalFields) {
	e.Offers = readMerchantRecipes(field("Offers"))
	if name != "villager" {
		return
	}
	e.VillagerXP = nbtNumberOr(field("Xp"), 0)
	e.lastGossipDecay, _ = nbtNumber(field("LastGossipDecay"))
	e.gossips = readVillagerGossips(field("Gossips"))
	data, hasData := field("VillagerData").(map[string]any)
	kind, _ := data["type"].(string)
	profession, _ := data["profession"].(string)
	region, ok := VillagerTypeID(strings.TrimPrefix(kind, "minecraft:"))
	if !ok {
		region, _ = VillagerTypeID("plains")
	}
	prof, _ := VillagerProfessionID(strings.TrimPrefix(profession, "minecraft:"))
	level := max(int32(1), nbtNumberOr(data["level"], 1))
	finalized := hasData || nbtTruth(field("VillagerDataFinalized"))
	if e.VillagerTypeID != region || e.VillagerProfID != prof || e.VillagerLevel != level || e.VillagerFinalized != finalized {
		e.MetaDirty = true
	}
	e.VillagerTypeID = region
	e.VillagerProfID = prof
	e.VillagerLevel = level
	e.VillagerFinalized = finalized
	e.Profession = villagerProfessionNames[prof]
}

func merchantSavedFields(e *Entity, name string, save map[string]any) {
	if e.Offers != nil {
		save["Offers"] = merchantRecipeNBT(e.Offers)
	}
	if name != "villager" {
		return
	}
	region := "plains"
	for id, n := range villagerTypeIDs {
		if n == e.VillagerTypeID {
			region = id
			break
		}
	}
	save["VillagerData"] = map[string]any{
		"type":       "minecraft:" + region,
		"profession": "minecraft:" + villagerProfessionNames[e.VillagerProfID],
		"level":      e.VillagerLevel,
	}
	save["VillagerDataFinalized"] = nbtBool(e.VillagerFinalized)
	save["Xp"] = e.VillagerXP
	save["Gossips"] = e.gossips.saved()
	save["LastGossipDecay"] = e.lastGossipDecay
}
