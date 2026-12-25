package server

import (
	"reflect"
	"strconv"
	"testing"

	"mc-go/internal/world"
)

func TestStorageLockNativeRoundTrip(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.SetFrozen(true)
	blocks := []string{"barrel", "hopper", "dispenser", "dropper", "red_shulker_box", "brewing_stand", "crafter", "furnace", "smoker", "blast_furnace"}
	want := map[string]any{"items": "minecraft:stick", "count": map[string]any{"min": int32(2)}}
	for i, block := range blocks {
		pos := world.Pos{X: i + 1, Y: 0, Z: 1}
		s.runSetblock("P", []string{strconv.Itoa(pos.X), "0", "1", block + `{CustomName:"Cargo",lock:{items:"stick",count:{min:2}}}`})
	}
	check := func(s *Server) {
		t.Helper()
		d := s.dims[dimOverworld]
		for i, block := range blocks {
			pos := world.Pos{X: i + 1, Y: 0, Z: 1}
			fields, ok := s.blockEntitySaveMap(d, pos)
			if !ok || !reflect.DeepEqual(fields["lock"], want) || fields["CustomName"] != "Cargo" {
				t.Fatalf("%s fields %#v", block, fields)
			}
			key := ItemStack{ID: world.ItemIDs["stick"], Count: 2}
			lock := d.beLocks[pos]
			if !lock.matches(s, key) || lock.matches(s, key.withCount(1)) {
				t.Fatalf("%s lock %#v", block, lock)
			}
		}
	}
	check(s)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	restored := nativeSaveTestServer(t)
	restored.WorldDir = s.WorldDir
	if err := restored.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	check(restored)
}
func TestStorageLockDeferredLoot(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "Looter", 6.5, 4, 8.5)
	d := p.dimension()
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	for _, block := range []string{"chest", "trapped_chest", "copper_chest", "barrel", "dispenser", "dropper", "shulker_box"} {
		s.runSetblock("Looter", []string{"8", "4", "8", block + `{lock:{items:"stick"},LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:7L}`})
		if !s.openBlockMenu(p, d.w.GetBlock(pos), pos) {
			t.Fatalf("%s did not consume use", block)
		}
		fields, _ := s.blockEntitySaveMap(d, pos)
		if p.window != nil || fields["LootTable"] != "minecraft:chests/simple_dungeon" || fields["LootTableSeed"] != int64(7) || fields["Items"] != nil {
			t.Fatalf("%s denial unpacked or opened %#v", block, fields)
		}
		if c := s.peekChest(d, pos); c != nil && c.openers != 0 {
			t.Fatalf("%s opener count %d", block, c.openers)
		}
	}
	s.runSetblock("Looter", []string{"8", "4", "8", "stone"})
	if d.beLocks[pos] != nil {
		t.Fatal("lock survived replacement")
	}
}

func TestDoubleChestLockIdentity(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	west, east := world.Pos{X: 8, Y: 4, Z: 8}, world.Pos{X: 9, Y: 4, Z: 8}
	place := func(x int, block string) { s.runSetblock("P", []string{strconv.Itoa(x), "4", "8", block}) }
	place(8, `chest[facing=north]{CustomName:"West",lock:{items:"stick"},Items:[{Slot:0b,id:"minecraft:diamond",count:7}]}`)
	before := s.peekChest(d, west)
	check := func(stage string) {
		t.Helper()
		if current := s.peekChest(d, west); current == nil || current != before || current.slots[0].Count != 7 || d.beLocks[west]["items"] != "minecraft:stick" || d.beNames[west] != "West" {
			t.Fatalf("%s lost first inventory, lock or name", stage)
		}
	}
	check("single")
	place(9, `chest[facing=north,type=right]{CustomName:"East",lock:{items:"feather"}}`)
	check("paired")
	if first, second, joined, blocked := s.chestView(d, west); !joined || blocked || first != east || second != west || d.beLocks[east]["items"] != "minecraft:feather" || d.containerCustomName(first, second) != "East" {
		t.Fatalf("paired chest %v %v joined=%t blocked=%t", first, second, joined, blocked)
	}
	place(9, "air")
	check("split")
	if _, _, joined, _ := s.chestView(d, west); joined || d.beLocks[east] != nil || d.beNames[east] != nil {
		t.Fatal("removed half still present")
	}
	place(8, "trapped_chest")
	if d.beLocks[west] != nil || d.beNames[west] != nil {
		t.Fatal("replacement retained previous lock")
	}
}
