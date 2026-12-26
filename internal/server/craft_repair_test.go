package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestRepairComponentInputs(t *testing.T) {
	pick := world.ItemIDs["stone_pickaxe"]
	left := ItemStack{ID: pick, Count: 1, Damage: 80}
	right := ItemStack{ID: pick, Count: 1, Damage: 100}
	for _, test := range []struct {
		name string
		edit func(*ItemStack)
	}{
		// An ordinary damaged pick cannot be granted in pairs with /item.
		// Isolate the count guard here without changing the component set.
		{"stacked", func(it *ItemStack) { it.Count = 2 }},
		{"no-damage", func(it *ItemStack) { it.Damage = 0; it.Limits.DamageRemoved = true }},
		{"no-limit", func(it *ItemStack) { it.Limits.MaxDamage = -1 }},
		{"different", func(it *ItemStack) { it.ID = world.ItemIDs["stone_shovel"] }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := left
			test.edit(&a)
			for _, g := range []craftGrid{{0: a, 4: right}, {3: right, 8: a}} {
				if out, id, ok := craftResult(g, nil); ok || !out.Empty() {
					t.Errorf("%s produced %s %+v", test.name, id, out)
				}
			}
		})
	}
	for _, tc := range []struct {
		label             string
		left, right, want ItemStack
	}{
		{"normal", left, right, ItemStack{ID: pick, Count: 1, Damage: 43}},
		{"clamped", ItemStack{ID: pick, Count: 1, Damage: 255}, right, ItemStack{ID: pick, Count: 1, Damage: 94}},
		{"custom", ItemStack{ID: pick, Count: 1, Damage: 229, Limits: ItemLimits{MaxDamage: 247, Unbreakable: true}},
			ItemStack{ID: pick, Count: 1, Damage: 91, Limits: ItemLimits{MaxDamage: 93}},
			ItemStack{ID: pick, Count: 1, Damage: 215, Limits: ItemLimits{MaxDamage: 247}}},
		{"overflow", ItemStack{ID: pick, Count: 1, Limits: ItemLimits{MaxDamage: 2147483647}},
			ItemStack{ID: pick, Count: 1, Limits: ItemLimits{MaxDamage: 2147483647}},
			ItemStack{ID: pick, Count: 1, Damage: 2126008813, Limits: ItemLimits{MaxDamage: 2147483647}}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			for _, g := range []craftGrid{{0: tc.left, 4: tc.right}, {3: tc.right, 8: tc.left}} {
				if out, _, ok := craftResult(g, nil); !ok || out != tc.want {
					t.Errorf("repair got %+v want %+v", out, tc.want)
				}
			}
		})
	}
}

func TestPlayerRepairExplicitZero(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "Repair", 0.5, 0.5, 0.5)
	stick := world.ItemIDs["stick"]
	a := ItemStack{ID: stick, Count: 1, Damage: 49, Limits: ItemLimits{MaxDamage: 50, MaxStackSize: 1}}
	b := ItemStack{ID: stick, Count: 1, Limits: ItemLimits{MaxDamage: 100, MaxStackSize: 1}}
	sess.setStack(slotCraftStart, a)
	sess.setStack(slotCraftStart+3, b)
	s.refreshCraftResult(sess)
	if got := sess.stackAt(slotCraftResult); !got.Empty() {
		t.Fatalf("missing damage gave %+v", got)
	}
	b.Limits.ZeroDamage = true
	sess.setStack(slotCraftStart+3, b)
	s.refreshCraftResult(sess)
	want := ItemStack{ID: stick, Count: 1, Limits: ItemLimits{MaxDamage: 100, ZeroDamage: true}}
	if got := sess.stackAt(slotCraftResult); got != want {
		t.Fatalf("preview %+v want %+v", got, want)
	}
	take, ok := sess.takeCraftResult(true, 0)
	if !ok || take.carried != want {
		t.Fatalf("pickup gave %+v", take)
	}
	for slot := int16(slotCraftResult); slot <= slotCraftStart+3; slot++ {
		if got := sess.stackAt(slot); !got.Empty() {
			t.Errorf("slot %d left %+v", slot, got)
		}
	}
}
