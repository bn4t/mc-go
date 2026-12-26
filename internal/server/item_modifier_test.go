package server

import "testing"

func TestDamageModifierLimits(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		item, modifier   string
		damage           int32
		applied, changed bool
	}{
		{"iron_sword", "0.8", 49, true, true},
		{"iron_sword[max_damage=9]", "0.5", 4, true, true},
		{"iron_sword[damage=137]", "0,add:true", 137, true, false},
		{"iron_sword[damage=137]", "-0.25,add:true", 199, true, true},
		{"iron_sword[damage=137]", "0.25,add:1b", 74, true, true},
		{"iron_sword[max_damage=100,damage=140]", "0.5,add:true", 50, true, true},
		{"iron_sword[!damage]", "0.5", 0, false, false},
		{"iron_sword[!max_damage,damage=25]", "0.5", 25, false, false},
		{"iron_sword[unbreakable={},damage=11]", "0.5", 11, false, false},
		{"stick[max_stack_size=1,max_damage=55]", "0.5", 0, false, false},
		{"stick[max_stack_size=1,max_damage=55,damage=0]", "0.5", 27, true, true},
		{"stick[max_stack_size=1,max_damage=55,damage=5]", "1", 0, true, true},
		{"elytra[max_damage=2147483647]", "-1", 2147483647, true, true},
		{"elytra[max_damage=2147483647]", "0.5", 1073741824, true, true},
	} {
		it, _, ok := s.parseItemStack([]string{tc.item}, 1)
		if !ok {
			t.Fatal(tc.item)
		}
		got, applied := applyTestModifier("{function:'set_damage',damage:"+tc.modifier+"}", it)
		changed := got != it
		if applied != tc.applied || changed != tc.changed || got.Damage != tc.damage || got.hasDamage() != it.hasDamage() || got.damageLimit() != it.damageLimit() {
			t.Errorf("%s %s damage %d changed %t applied %t limits %+v", tc.item, tc.modifier, got.Damage, changed, applied, got.Limits)
		}
	}
}
