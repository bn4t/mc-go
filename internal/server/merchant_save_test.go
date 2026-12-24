package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestMerchantSaveDefaults(t *testing.T) {
	var e Entity
	fields := map[string]any{}
	load := func() { loadMerchant(&e, "villager", func(k string) any { return fields[k] }) }
	save := func() map[string]any { out := map[string]any{}; merchantSavedFields(&e, "villager", out); return out }
	load()
	expect := map[string]any{
		"VillagerData":          map[string]any{"profession": "minecraft:none", "type": "minecraft:plains", "level": int32(1)},
		"VillagerDataFinalized": int8(0), "Xp": int32(0),
		"Gossips": nbt.List{}, "LastGossipDecay": int64(0),
	}
	if got := save(); e.Offers != nil || !reflect.DeepEqual(got, expect) {
		t.Fatalf("absent trader data %#v", got)
	}
	fields["Offers"] = map[string]any{"Recipes": nbt.List{}}
	fields["VillagerData"] = map[string]any{"profession": "unknown", "type": "swamp", "level": int32(7)}
	fields["VillagerDataFinalized"] = int8(0)
	fields["Xp"] = int32(-1)
	e.MetaDirty = false
	load()
	expect["Offers"] = map[string]any{}
	expect["VillagerData"] = map[string]any{"profession": "minecraft:none", "type": "minecraft:swamp", "level": int32(7)}
	expect["VillagerDataFinalized"] = int8(1)
	expect["Xp"] = int32(-1)
	if got := save(); e.Offers == nil || !e.MetaDirty || !reflect.DeepEqual(got, expect) {
		t.Fatalf("empty offers or holder fallback %#v, dirty %v", got, e.MetaDirty)
	}
	e.MetaDirty = false
	load()
	if e.MetaDirty {
		t.Fatal("unchanged holder dirtied metadata")
	}
	fields["VillagerData"] = map[string]any{"profession": "nitwit", "level": int32(-3)}
	load()
	if !e.MetaDirty || e.VillagerLevel != 1 || e.Profession != "nitwit" {
		t.Fatalf("level %d profession %q dirty %v", e.VillagerLevel, e.Profession, e.MetaDirty)
	}
}

func TestMerchantRecipeEncoding(t *testing.T) {
	entry := map[string]any{
		"buy":  map[string]any{"id": "wheat", "count": int32(0)},
		"sell": map[string]any{"id": "bread", "count": int32(0)},
		"uses": int32(0), "maxUses": int32(4), "priceMultiplier": float32(0), "xp": int32(1),
		"rewardExp": int8(1), "demand": int32(0), "specialPrice": int32(0),
	}
	recipe := func(row map[string]any) map[string]any {
		return map[string]any{"Recipes": nbt.List{Elem: nbt.TagCompound, Items: []any{row}}}
	}
	offers := readMerchantRecipes(recipe(entry))
	if len(offers) != 1 {
		t.Fatalf("recipe count %d", len(offers))
	}
	o := offers[0]
	if o.buy.ID != world.ItemIDs["wheat"] || o.sell.ID != world.ItemIDs["bread"] || !o.buyB.Empty() || !o.rewardExp || o.maxUses != 4 || o.xp != 1 {
		t.Fatalf("recipe defaults %+v", o)
	}
	expected := recipe(map[string]any{
		"buy":  map[string]any{"id": "minecraft:wheat", "count": int32(1)},
		"sell": map[string]any{"id": "minecraft:bread", "count": int32(1)},
	})
	if got := merchantRecipeNBT(offers); !reflect.DeepEqual(got, expected) {
		t.Fatalf("default omission %#v", got)
	}
	entry["buy"] = map[string]any{"id": "minecraft:diamond_sword", "count": int32(2)}
	entry["sell"] = map[string]any{"id": "minecraft:bread", "count": int32(65)}
	entry["buyB"] = map[string]any{"id": "minecraft:paper", "count": int32(99)}
	entry["uses"], entry["maxUses"], entry["xp"] = int32(-1), int32(-3), int32(-1)
	entry["specialPrice"], entry["demand"] = int32(-2), int32(-3)
	entry["priceMultiplier"], entry["rewardExp"] = float32(.15), int8(0)
	offers = readMerchantRecipes(recipe(entry))
	saved := merchantRecipeNBT(offers)
	if !reflect.DeepEqual(saved, recipe(entry)) {
		t.Fatalf("non-default fields %#v", saved)
	}
	entry["buy"].(map[string]any)["count"] = int32(44)
	offers[0].uses++
	if row := saved["Recipes"].(nbt.List).Items[0].(map[string]any); row["uses"] != int32(-1) || row["buy"].(map[string]any)["count"] != int32(2) {
		t.Fatalf("mutable save fields %#v", saved)
	}
}
