package server

import (
	"mc-go/internal/world"
	"reflect"
	"testing"
)

func TestMachineTagReplacement(t *testing.T) {
	s := New("unused")
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	load := func(input string) map[string]any {
		t.Helper()
		s.runSetblock("", []string{"8", "-60", "8", input, "strict"})
		fields, ok := s.blockEntitySaveMap(d, pos)
		if !ok {
			t.Fatalf("%s had no record", input)
		}
		return fields
	}
	fields := load(`crafter{triggered:-13,crafting_ticks_remaining:-4,disabled_slots:[I;1,2,3,-1,1,10],Items:[{Slot:1b,id:"minecraft:stone",count:3}]}`)
	if !reflect.DeepEqual(fields["disabled_slots"], []int32{2, 3}) || fields["triggered"] != int32(-13) || fields["crafting_ticks_remaining"] != int32(-4) {
		t.Fatal(fields)
	}
	blank := load("crafter{}")
	c := s.containerAt(d, pos)
	if c.disabled != 0 || c.triggered != 0 || c.craftingTicks != 0 || !c.slots[1].Empty() {
		t.Fatal(blank)
	}
	s.restoreBlockEntity(d, fields)
	if after, _ := s.blockEntitySaveMap(d, pos); !reflect.DeepEqual(fields, after) {
		t.Fatalf("saved %v restored %v", fields, after)
	}
	fields = load(`crafter{disabled_slots:[I;3],LootTable:"demo:loot",Items:[{Slot:3b,id:"minecraft:stone",count:3}]}`)
	if c.lootTable != "demo:loot" || c.disabled != 8 || !c.slots[3].Empty() {
		t.Fatal(fields)
	}
	fields = load("comparator{OutputSignal:77777777}")
	if fields["OutputSignal"] != int32(77777777) || load("comparator{}")["OutputSignal"] != int32(0) {
		t.Fatal(fields)
	}
}

func TestMachineBrewResumesAfterRestore(t *testing.T) {
	s := New("unused")
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	c := containerPlace(t, s, "brewing_stand", pos)
	c.slots[brewPotionFirst] = ItemStack{ID: world.ItemIDs["potion"], Count: 1, Potion: "water"}
	c.slots[brewIngredient] = ItemStack{ID: world.ItemIDs["nether_wart"], Count: 2}
	fields, ok := s.blockEntitySaveMap(d, pos)
	if !ok {
		t.Fatal("no brewing_stand record")
	}
	fields["BrewTime"], fields["Fuel"] = int32(65538), int32(260)
	clear(c.slots)
	s.restoreBlockEntity(d, fields)
	if c.brewTime != 2 || c.fuel != 4 || c.brewed != world.ItemIDs["nether_wart"] {
		t.Fatalf("restore brew=%d fuel=%d ingredient=%d", c.brewTime, c.fuel, c.brewed)
	}
	s.brewingTick(d, pos, c)
	if c.brewTime != 1 {
		t.Fatal("restored brew stopped", c.brewTime)
	}
	s.brewingTick(d, pos, c)
	if c.brewTime != 0 || c.fuel != 4 || c.slots[brewPotionFirst].Potion != "awkward" || c.slots[brewIngredient].Count != 1 {
		t.Fatalf("completed brew %d fuel %d result %s leftover %d", c.brewTime, c.fuel, c.slots[brewPotionFirst].Potion, c.slots[brewIngredient].Count)
	}
}
