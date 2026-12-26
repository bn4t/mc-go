package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestModifierLevelFailures(t *testing.T) {
	const absent = "{type:'enchantment_level',amount:1}"
	const badCount = "{function:'set_count',count:" + absent + "}"
	const partial = "[{function:'set_count',count:100}," + badCount + "]"
	st := ItemStack{ID: world.ItemIDs["stone"], Count: 7}
	read := func(tok string) itemModifier {
		t.Helper()
		ops, _, ok := parseItemModifier(tok, 1)
		if !ok {
			t.Fatalf("rejected %s", tok)
		}
		return ops
	}
	ops := read(partial)
	got, applied, failure := ops.apply(st, modifierSource{})
	if failure == nil || applied || got != st {
		t.Fatalf("detached slot got %v applied %t failure %v", got, applied, failure)
	}
	inPlace, applied, failure := ops.applyInPlace(st, modifierSource{})
	if failure == nil || !applied || inPlace.Count != 100 {
		t.Fatalf("block got %v applied %t failure %v", inPlace, applied, failure)
	}
	maximum := st
	maximum.Count = 99
	items := itemsNBT([]ItemStack{inPlace, maximum})
	if len(items.Items) != 1 {
		t.Fatalf("invalid count retained or neighbor lost: %+v", items)
	}
	item := items.Items[0].(map[string]any)
	if item["Slot"] != int8(1) || item["count"] != int32(99) {
		t.Fatalf("neighbor %+v", item)
	}
	back := read("{function:'set_count',count:-37,add:true}")
	got, applied, failure = back.applyInPlace(inPlace, modifierSource{})
	if failure != nil || !applied || got.Count != 63 {
		t.Fatalf("after recovery got %v applied %t failure %v", got, applied, failure)
	}
	if _, applied, failure := read(badCount).apply(ItemStack{}, modifierSource{}); failure == nil || applied {
		t.Fatal("empty count did not evaluate its provider")
	}
	for _, tok := range []string{
		"{function:'set_count',count:" + absent + ",conditions:[{condition:'killed_by_player'}]}",
		"{function:'set_damage',damage:" + absent + "}",
		"{function:'set_count',count:8,conditions:[{condition:'value_check',value:1,range:{min:2,max:" + absent + "}}]}",
	} {
		if got, applied, failure := read(tok).apply(st, modifierSource{}); got != st || applied || failure != nil {
			t.Errorf("unexpected evaluation for %s", tok)
		}
	}
}

func TestModifierLevelAmounts(t *testing.T) {
	for _, tc := range []struct {
		amount string
		valid  bool
	}{
		{"0", true},
		{"{type:'levels_squared',added:3}", true},
		{"{type:'linear',base:1,per_level_above_first:2}", true},
		{"{type:'clamped',value:1,min:-1,max:2}", true},
		{"{type:'lookup',values:[1.0,2.0],fallback:0}", true},
		{"{type:'fraction',numerator:1,denominator:{type:'exponent',base:2,power:3}}", true},
		{"{type:'constant',value:1}", false},
		{"{type:'lookup',values:['a'],fallback:1}", false},
		{"{type:'clamped',value:1,min:2,max:2}", false},
		{"{type:'exponent',base:3,exponent:2}", false},
		{"{type:'linear',base:2}", false},
		{"'bad'", false},
	} {
		ops, _, ok := parseItemModifier("{function:'set_count',count:{type:'enchantment_level',amount:"+tc.amount+"}}", 1)
		if ok != tc.valid {
			t.Errorf("parsed %s = %t", tc.amount, ok)
		}
		if ok {
			if _, _, failure := ops.apply(ItemStack{}, modifierSource{}); failure == nil {
				t.Errorf("unexpected level for %s", tc.amount)
			}
		}
	}
}
