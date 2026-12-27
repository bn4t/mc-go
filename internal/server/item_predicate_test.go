package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestItemFilterAlternatives(t *testing.T) {
	s := &Server{}
	stack := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 5}
	var err error
	stack.CustomData, err = newItemCustomData(map[string]any{"label": "a|b,c", "n": int32(7)})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		input string
		want  bool
	}{
		{"*", true},
		{"*[]", true},
		{"*[!count]", false},
		{"*[count=1|count=5,!count=2]", true},
		{"*[count=1|count=5,!count=5]", false},
		{"*[count=1|count=2,count=5]", false},
		{"*[count=5,count=4]", false},
		{"*[count~{max:4}|!damage]", true},
		{"*[count={min:3,max:5}]", true},
		{"*[count~{min:6}]", false},
		{"*[count~{min:2147483648L}]", true},
		{"#planks[!count=1]", true},
		{"#planks[!count=5]", false},
		{"minecraft:stone[count=5]", false},
		{"minecraft:oak_planks[!damage]", true},
		{"*[custom_data~{label:'a|b,c'}|count=2]", true},
		{"*[!custom_data~{label:'a|b,c'}|count=2]", false},
		{"*[count=1|custom_data={n:7,label:'a|b,c'}]", true},
		{"*[custom_data={n:7}]", false},
	} {
		p, bad := s.parseItemPredicate(tc.input, 0)
		if bad != nil || itemPredicateMatch(p, stack) != tc.want {
			t.Errorf("%s want %t, parse error %v", tc.input, tc.want, bad)
		}
		if itemPredicateMatch(p, ItemStack{}) {
			t.Errorf("%s matched empty slot", tc.input)
		}
	}
}

func TestItemFilterLimits(t *testing.T) {
	s := &Server{}
	tool := ItemStack{ID: world.ItemIDs["iron_pickaxe"], Count: 1, Damage: 7}
	for _, tc := range []struct {
		input string
		want  bool
	}{
		{"*[max_damage=250,damage=7]", true},
		{"*[damage~{damage:7,durability:243}]", true},
		{"*[damage~{damage:7,durability:244}]", false},
		{"*[!damage~{durability:{min:244}}]", true},
		{"*[max_stack_size=1]", true},
		{"*[count=1|damage=0]", true},
	} {
		p, bad := s.parseItemPredicate(tc.input, 0)
		if bad != nil || itemPredicateMatch(p, tool) != tc.want {
			t.Errorf("%s want %t, parse error %v", tc.input, tc.want, bad)
		}
	}
	for _, invalid := range []string{"*x", "#*", "minecraft:*", "*[", "*[,count]", "*[count=1|]", "*[count=1|count=bad]", "*[count={max:1,min:2}]", "*[max_damage=0]", "*[damage=-3]", "*[damage~{damage:bad}]", "*[unknown_test]"} {
		if _, bad := s.parseItemPredicate(invalid, 0); bad == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
}

func TestItemFilterPackTags(t *testing.T) {
	s := &Server{configItemTags: map[string][]string{"demo:tools": {"minecraft:iron_pickaxe"}, "minecraft:planks": {"minecraft:apple"}}}
	tool := ItemStack{ID: world.ItemIDs["iron_pickaxe"], Count: 1}
	for _, tc := range []struct {
		arg   string
		stack ItemStack
		want  bool
	}{
		{"#demo:tools[count=1]", tool, true},
		{"#demo:tools[count=2]", tool, false},
		{"#planks", ItemStack{ID: world.ItemIDs["apple"], Count: 1}, true},
		{"#planks", ItemStack{ID: world.ItemIDs["oak_planks"], Count: 1}, false},
	} {
		p, err := s.parseItemPredicate(tc.arg, 0)
		if err != nil || itemPredicateMatch(p, tc.stack) != tc.want {
			t.Errorf("%s stack %d want %t, parse error %v", tc.arg, tc.stack.ID, tc.want, err)
		}
	}
	if _, bad := s.parseItemPredicate("#demo:absent", 0); bad == nil {
		t.Fatal("accepted missing tag")
	}
}
