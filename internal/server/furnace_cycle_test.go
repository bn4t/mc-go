package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestFurnaceHeatTransitions(t *testing.T) {
	s := nativeSaveTestServer(t)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 1, Y: 0, Z: 1}
	s.runSetblock("P", []string{"1", "0", "1", `smoker[facing=east]{CustomName:"Tea",lock:{items:"stick"},cooking_total_time:2s,Items:[{Slot:0b,id:"minecraft:beef",count:1},{Slot:1b,id:"minecraft:bamboo",count:1}]}`})
	f := s.furnaceAt(d, pos)
	check := func(lit string, want [4]int32) {
		t.Helper()
		b := world.BlockProperties(d.w.GetBlock(pos))
		if b["facing"] != "east" || b["lit"] != lit || s.furnaceAt(d, pos) != f || d.beNames[pos] != "Tea" || d.beLocks[pos]["items"] != "minecraft:stick" {
			t.Fatalf("live storage changed on lit=%s: %v %v %v", lit, b, d.beNames[pos], d.beLocks[pos])
		}
		if got := f.properties(); got != want {
			t.Fatalf("timers %v, want %v", got, want)
		}
	}
	s.furnaceTickStep()
	check("true", [4]int32{25, 25, 1, 2})
	s.furnaceTickStep()
	check("true", [4]int32{24, 25, 0, 100})
	for range 24 {
		s.furnaceTickStep()
	}
	check("false", [4]int32{0, 25, 0, 100})
	if !f.slots[0].Empty() || !f.slots[1].Empty() || !itemNamed(f.slots[2], "cooked_beef") || f.used["minecraft:cooked_beef_from_smoking"] != 1 {
		t.Fatalf("inventory %v recipes %v", f.slots, f.used)
	}
}

func TestFurnaceCoolingAndRemainders(t *testing.T) {
	stack := func(name string, count int32) ItemStack { return ItemStack{ID: world.ItemIDs[name], Count: count} }
	f := furnaceData{kind: menuFurnace, cook: 9, cookTotal: 200, burn: 1, burnTotal: 100}
	f.slots[0] = stack("wet_sponge", 2)
	if f.advanceCooking() || f.cook != 7 || f.burn != 0 {
		t.Fatalf("cooling %+v", f)
	}
	f.slots[1] = stack("lava_bucket", 1)
	f.cookTotal = 9
	if !f.advanceCooking() || f.slots[1] != stack("bucket", 1) || f.burn != 20000 {
		t.Fatalf("refill %+v", f)
	}
	if !f.advanceCooking() || f.slots != [3]ItemStack{stack("wet_sponge", 1), stack("water_bucket", 1), stack("sponge", 1)} || f.cook != 0 || f.cookTotal != 200 {
		t.Fatalf("finish %+v", f)
	}
	f.cook = 199
	f.slots[2] = stack("sponge", 64)
	if f.advanceCooking() || f.cook != 0 || f.slots[0].Count != 1 {
		t.Fatalf("full %+v", f)
	}
}
