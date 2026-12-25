package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestPiglinInventorySlots(t *testing.T) {
	e := &Entity{Living: true, Type: mustEntityType("piglin")}
	makeStack := func(id string, n int32) ItemStack { return ItemStack{ID: world.ItemIDs[id], Count: n} }
	for _, id := range []string{"iron_ingot", "diamond", "copper_ingot", "lapis_lazuli", "leather", "obsidian", "stone", "dirt"} {
		if left := e.storePiglinStack(makeStack(id, 62)); !left.Empty() {
			t.Fatal("empty slot rejected", id)
		}
	}
	if len(e.PiglinInventory) != 8 {
		t.Fatal(len(e.PiglinInventory))
	}
	if left := e.storePiglinStack(makeStack("gold_nugget", 3)); left.Count != 3 {
		t.Fatal("ninth item admitted")
	}
	if left := e.storePiglinStack(makeStack("copper_ingot", 5)); left.Count != 3 || e.PiglinInventory[2].Count != 64 {
		t.Fatal("partial insertion into a full inventory")
	}
	before := e.piglinInventoryNBT()
	e.loadPiglinInventory(int32(257), nil)
	if !e.CannotHunt || !reflect.DeepEqual(before, e.piglinInventoryNBT()) {
		t.Fatal("missing inventory changed storage")
	}
	e.loadPiglinInventory(float32(.6), map[string]any{})
	if e.CannotHunt || !reflect.DeepEqual(before, e.piglinInventoryNBT()) {
		t.Fatal("non-list changed storage")
	}
	e.loadPiglinInventory(nil, nbt.List{Elem: nbt.TagInt, Items: []any{int32(1)}})
	if len(e.PiglinInventory) != 0 {
		t.Fatal("malformed list did not replace inventory")
	}
}

func TestPiglinInventoryPassengerReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"pig", "1", "2", "1", `{NoAI:1b,NoGravity:1b,Passengers:[{id:"minecraft:piglin",NoAI:1b,CannotHunt:-1b,Inventory:[{id:"minecraft:gold_nugget",count:63},{id:"minecraft:gold_nugget",count:3},{id:"minecraft:stone",count:2,components:{"minecraft:repair_cost":7}}]}]}`})
	check := func(s *Server) {
		t.Helper()
		n := 0
		for _, e := range s.entities.All() {
			if e.Type != mustEntityType("piglin") {
				continue
			}
			n++
			items := e.PiglinInventory
			if e.Riding == 0 || !e.CannotHunt || len(items) != 3 || items[0].Count != 64 || items[1].Count != 2 || items[2].RepairCost != 7 || e.ExtraNBT["Inventory"] != nil || e.ExtraNBT["CannotHunt"] != nil {
				t.Fatalf("piglin parent %d hunt %t saved inventory %#v", e.Riding, e.CannotHunt, e.piglinInventoryNBT())
			}
		}
		if n != 1 {
			t.Fatalf("piglin count %d", n)
		}
	}
	check(s)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	if err := cold.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	check(cold)
}
