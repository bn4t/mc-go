package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestFurnaceFuelSet(t *testing.T) {
	if len(fuelTicks) != 280 {
		t.Fatalf("got %d furnace fuels, want 280", len(fuelTicks))
	}
	for name, ticks := range fuelTicks {
		id, ok := world.ItemID(name)
		if !ok || ticks <= 0 || !isFuelItem(id) {
			t.Fatalf("unusable fuel %s (%d ticks)", name, ticks)
		}
		if !furnaceAccepts(&furnaceData{kind: menuFurnace}, furnaceFuel, ItemStack{ID: id, Count: 1}) {
			t.Fatalf("fuel transfer refused %s", name)
		}
	}
	for name, want := range map[string]int32{
		"scaffolding": 50, "light_blue_carpet": 67, "leaf_litter": 100,
		"bamboo_mosaic_slab": 150, "wooden_spear": 200, "cherry_shelf": 300, "mangrove_hanging_sign": 800,
		"bamboo_chest_raft": 1200, "charcoal": 1600, "blaze_rod": 2400, "dried_kelp_block": 4001,
		"coal_block": 16000, "lava_bucket": 20000,
		"warped_door": 0, "crimson_planks": 0, "warped_shelf": 0, "crimson_hanging_sign": 0, "bucket": 0,
	} {
		id, ok := world.ItemID(name)
		if !ok || fuelTicks[name] != want || isFuelItem(id) != (want > 0) {
			t.Errorf("fuel %q gives %d, want %d", name, fuelTicks[name], want)
		}
	}
}
