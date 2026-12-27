package server

import "testing"

func TestItemSlotRangeAliases(t *testing.T) {
	for _, tt := range []struct {
		name        string
		first, last int32
	}{
		{"contents", 0, 0}, {"weapon", 98, 98}, {"horse.*", 500, 514}, {"player.crafting.*", 500, 503}, {"container.*", 0, 53},
	} {
		ids, ok := expandSlotRange(tt.name)
		if !ok || len(ids) != int(tt.last-tt.first)+1 {
			t.Fatalf("%s slots %v", tt.name, ids)
		}
		for j, id := range ids {
			if want := tt.first + int32(j); id != want {
				t.Errorf("%s[%d]=%d want %d", tt.name, j, id, want)
			}
		}
		single, isSingle := parseItemSlot(tt.name)
		if (len(ids) == 1) != isSingle || isSingle && single != tt.first {
			t.Fatalf("single slot %s = %d, %v", tt.name, single, isSingle)
		}
	}
}

// The /item slot registry maps every name to one global index, measured
// off the real server (see item_slots.tsv and TestItemCommandParity). The
// numbered families alias: hotbar.N is container.N, and inventory.N is
// container.9+N. The player has 0-35; container.36-53 and horse.4-14 are
// known names it does not have.
func TestItemSlotRegistry(t *testing.T) {
	for _, tc := range []struct {
		name string
		want int32
	}{
		{"container.0", 0},
		{"container.35", 35},
		{"container.53", 53},
		{"hotbar.0", 0},
		{"hotbar.8", 8},
		{"inventory.0", 9},
		{"inventory.26", 35},
		{"enderchest.0", 200},
		{"weapon.mainhand", itemSlotMainhand},
		{"weapon.offhand", itemSlotOffhand},
		{"armor.feet", itemSlotFeet},
		{"armor.head", itemSlotHead},
		{"armor.body", itemSlotBody},
		{"player.cursor", itemSlotCursor},
		{"player.crafting.0", 500},
		{"horse.0", 500},
		{"horse.3", 503},
		{"horse.14", 514},
	} {
		id, ok := parseItemSlot(tc.name)
		if !ok || id != tc.want {
			t.Errorf("%s: got (%d, %v), want (%d, true)", tc.name, id, ok, tc.want)
		}
	}
	for _, name := range []string{
		"container.54", "hotbar.9", "inventory.27", "horse.15",
		"container.00", "container.01", "inventory.09", "hotbar.00", "horse.01", "player.crafting.01", "enderchest.001",
		"bogus.0", "container", "container.0.5", "Container.0",
	} {
		if id, ok := parseItemSlot(name); ok {
			t.Errorf("%s: parsed as %d, want unknown", name, id)
		}
	}
	for id := int32(0); id <= 35; id++ {
		if !playerSlotValid(id) {
			t.Errorf("container.%d: player should have it", id)
		}
	}
	for _, id := range []int32{36, 40, 41, 53, 504, 514} {
		if playerSlotValid(id) {
			t.Errorf("index %d: player should not have it", id)
		}
	}
	// 0-8 are the hotbar slots of the window, 9-35 line up directly.
	for id := int32(0); id <= 8; id++ {
		if got := entityMainSlot(id); got != int16(slotHotbarStart+id) {
			t.Errorf("index %d: maps to %d, want %d", id, got, slotHotbarStart+id)
		}
	}
	for id := int32(9); id <= 35; id++ {
		if got := entityMainSlot(id); got != int16(id) {
			t.Errorf("index %d: maps to %d, want %d", id, got, id)
		}
	}
}
