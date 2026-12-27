package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestItemEnchantmentPredicate(t *testing.T) {
	st, _, ok := parseItemPatch(`enchantments={unbreaking:1,"minecraft:efficiency":2},stored_enchantments={efficiency:1}`, 0)
	if !ok || st.Ench != "efficiency:2,unbreaking:1" || st.StoredEnch != "efficiency:1" {
		t.Fatalf("canonical maps active=%q stored=%q", st.Ench, st.StoredEnch)
	}
	st.ID, st.Count = world.ItemIDs["stone_shovel"], 1
	for _, tc := range []struct {
		tests string
		want  bool
	}{
		{"enchantments={efficiency:2,unbreaking:1},stored_enchantments={efficiency:1}", true},
		{"enchantments={efficiency:2}", false},
		{"!stored_enchantments={efficiency:2}", true},
		{"enchantments,stored_enchantments,count=2", false},
		{"!stored_enchantments", false},
	} {
		pred, bad := (&Server{}).parseItemPredicate("stone_shovel["+tc.tests+"]", 0)
		if bad != nil || itemPredicateMatch(pred, st) != tc.want {
			t.Errorf("%s want match=%t, parse error=%v", tc.tests, tc.want, bad)
		}
	}
}
