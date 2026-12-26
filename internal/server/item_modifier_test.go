package server

import "testing"

func TestDamageModifierLimits(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		item, modifier string
		damage         int32
		changed        bool
	}{
		{"iron_sword", "0.8", 49, true},
		{"iron_sword[max_damage=9]", "0.5", 4, true},
		{"iron_sword[damage=137]", "0,add:true", 137, false},
		{"iron_sword[damage=137]", "-0.25,add:true", 199, true},
		{"iron_sword[damage=137]", "0.25,add:1b", 74, true},
		{"iron_sword[max_damage=100,damage=140]", "0.5,add:true", 50, true},
		{"iron_sword[!damage]", "0.5", 0, false},
		{"iron_sword[!max_damage,damage=25]", "0.5", 25, false},
		{"iron_sword[unbreakable={},damage=11]", "0.5", 11, false},
		{"stick[max_stack_size=1,max_damage=55]", "0.5", 0, false},
		{"stick[max_stack_size=1,max_damage=55,damage=0]", "0.5", 27, true},
		{"stick[max_stack_size=1,max_damage=55,damage=5]", "1", 0, true},
		{"elytra[max_damage=2147483647]", "-1", 2147483647, true},
		{"elytra[max_damage=2147483647]", "0.5", 1073741824, true},
	} {
		it, _, ok := s.parseItemStack([]string{tc.item}, 1)
		if !ok {
			t.Fatal(tc.item)
		}
		got, changed := applySetDamage("{function:'set_damage',damage:"+tc.modifier+"}", it)
		if changed != tc.changed || got.Damage != tc.damage || got.hasDamage() != it.hasDamage() || got.damageLimit() != it.damageLimit() || !changed && got != it {
			t.Errorf("%s %s damage %d changed %t limits %+v", tc.item, tc.modifier, got.Damage, changed, got.Limits)
		}
	}
}
