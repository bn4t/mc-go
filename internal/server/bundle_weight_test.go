package server

import (
	"bytes"
	"math/big"
	"testing"

	"mc-go/internal/protocol"
)

func TestBundleMergingAndOrder(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	parse := func(raw string) ItemStack {
		it, _, ok := s.parseItemStack([]string{raw}, 1)
		if !ok {
			t.Fatal(raw)
		}
		return it
	}
	// Picking up the bundle realizes its direct templates. Equivalent
	// component values then merge into the first matching entry.
	holder := parse(`bundle[bundle_contents=[{id:"bee_nest",components:{bees:[]}}]]`)
	equivalent := parse(`bundle[bundle_contents=["bee_nest"]]`)
	if holder.Stackable(equivalent) {
		t.Fatal("explicit patch lost before editing")
	}
	bundleToggle(&holder, -1)
	if !holder.Stackable(equivalent) {
		t.Fatal("default patch still present after editing")
	}
	nest := parse("bee_nest").withCount(4)
	if bundleInsert(&holder, &nest) != 4 || !nest.Empty() || bundleRemove(&holder).Count != 5 {
		t.Fatal("did not combine default nests")
	}
	holder = parse(`bundle[bundle_contents=[{id:"stone",components:{custom_data:{q:1,a:2}}},"sand"]]`)
	stone := parse(`stone[custom_data={a:2,q:1}]`).withCount(9)
	first := bundleItemsForEdit(holder)[0]
	if first.customWire == stone.customWire {
		t.Fatal("missing order control")
	}
	if bundleInsert(&holder, &stone) != 9 {
		t.Fatal("did not insert stone")
	}
	got := bundleRemove(&holder)
	if got.Count != 10 || got.customWire != first.customWire {
		t.Fatal("existing order lost on merge")
	}
	if !bundleRemove(&holder).Stackable(parse("sand")) || holder.Bundle != "" {
		t.Fatal("remaining entry changed")
	}
	holder = parse(`bundle[bundle_contents=["bundle"]]`)
	other := parse("bundle")
	if bundleInsert(&holder, &other) != 1 || len(bundleItems(holder)) != 2 {
		t.Fatal("unstackable items were combined")
	}

	holder = parse(`bundle[bundle_contents=["sand"],max_stack_size=8]`)
	_ = bundleRemove(&holder)
	stone = parse("stone")
	bundleInsert(&holder, &stone)
	want := parse(`bundle[max_stack_size=8,bundle_contents=["stone"]]`)
	var b, c protocol.Buffer
	writeSlot(&b, holder)
	writeSlot(&c, want)
	if !bytes.Equal(b.Bytes(), c.Bytes()) {
		t.Fatalf("refill order %x want %x", b.Bytes(), c.Bytes())
	}
}

func TestBundleEffectiveWeight(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	parse := func(raw string) ItemStack {
		it, _, ok := s.parseItemStack([]string{raw}, 1)
		if !ok {
			t.Fatalf("rejected %s", raw)
		}
		return it
	}
	for _, tc := range []struct {
		input string
		n, d  int64
		edit  bool
	}{
		{"bundle", 1, 16, true},
		{"blue_bundle", 1, 16, true},
		{"bundle[!bundle_contents]", 1, 1, false},
		{"bundle[!bundle_contents,max_stack_size=8]", 1, 8, false},
		{"stone[bundle_contents=[]]", 1, 16, false},
		{`stone[bundle_contents=["paper"]]`, 5, 64, false},
		{`stone[max_stack_size=8]`, 1, 8, false},
		{`stone[max_stack_size=99]`, 1, 99, false},
		{`stone[!max_stack_size]`, 1, 1, false},
		{`bee_nest[bees=[]]`, 1, 64, false},
		{`bee_nest[bees=[{entity_data:{id:"bee"},ticks_in_hive:3,min_ticks_in_hive:30}]]`, 1, 1, false},
		{`stone[bundle_contents=[],bees=[{entity_data:{id:"bee"},ticks_in_hive:3,min_ticks_in_hive:30}]]`, 1, 16, false},
		{`bundle[bundle_contents=[{id:"stone",count:3,components:{max_stack_size:4}}]]`, 13, 16, true},
		{`bundle[bundle_contents=[{id:"bundle",components:{"!bundle_contents":{}}}]]`, 17, 16, true},
	} {
		it := parse(tc.input)
		if got := bundleWeight(it, 0); got.Cmp(big.NewRat(tc.n, tc.d)) != 0 || it.canEditBundle() != tc.edit {
			t.Errorf("%s weighs %v editable %v, want %d/%d editable %v", tc.input, got, it.canEditBundle(), tc.n, tc.d, tc.edit)
		}
	}
	// 1/3 leaves room for four sevenths. A further seventh must
	// leave both stacks untouched.
	holder := parse(`bundle[bundle_contents=[{id:"stone",components:{max_stack_size:3}}]]`)
	source := parse(`stone[max_stack_size=7]`).withCount(7)
	if n := bundleInsert(&holder, &source); n != 4 || source.Count != 3 {
		t.Fatalf("inserted %d left %d", n, source.Count)
	}
	before := holder
	if n := bundleInsert(&holder, &source); n != 0 || source.Count != 3 || holder != before {
		t.Fatalf("overfill %d left %d", n, source.Count)
	}
	top := bundleRemove(&holder)
	if top.Count != 4 || top.stackLimit() != 7 || bundleRemove(&holder).stackLimit() != 3 {
		t.Fatal("merged unlike stack limits")
	}
}
