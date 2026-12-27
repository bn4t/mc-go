package server

import (
	"mc-go/internal/world"
	"reflect"
	"testing"
)

func TestPendingHopperLootNativePersistence(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.SetFrozen(true)
	pos := world.Pos{X: 1, Y: 0, Z: 1}
	s.runSetblock("P", []string{"1", "0", "1", `hopper{TransferCooldown:2,CustomName:"Reserve",lock:{items:"stick"},LootTable:"chests/simple_dungeon",LootTableSeed:92L,Items:[{Slot:1b,id:"minecraft:stone",count:3}]}`, "strict"})
	restart := func(core *Server) *Server {
		t.Helper()
		if err := core.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		restored := nativeSaveTestServer(t)
		restored.WorldDir = core.WorldDir
		if err := restored.LoadWorld(); err != nil {
			t.Fatal(err)
		}
		restored.SetFrozen(true)
		return restored
	}
	checkSealed := func(core *Server, cooldown int32) {
		t.Helper()
		d := core.dims[dimOverworld]
		fields, ok := core.blockEntitySaveMap(d, pos)
		if !ok || fields["LootTable"] != "minecraft:chests/simple_dungeon" || fields["LootTableSeed"] != int64(92) || fields["Items"] != nil || fields["CustomName"] != "Reserve" || fields["TransferCooldown"] != cooldown || !reflect.DeepEqual(fields["lock"], map[string]any{"items": "minecraft:stick"}) {
			t.Fatalf("sealed record %#v", fields)
		}
		for _, item := range core.hopperAt(d, pos).slots {
			if !item.Empty() {
				t.Fatal("hidden slots populated")
			}
		}
	}
	checkSealed(s, 2)
	s = restart(s)
	checkSealed(s, 2)
	s.storageTickStep()
	checkSealed(s, 1)
	s.storageTickStep()
	d := s.dims[dimOverworld]
	want := []ItemStack{
		{ID: world.ItemIDs["gunpowder"], Count: 3},
		{ID: world.ItemIDs["wheat"], Count: 1},
		{ID: world.ItemIDs["wheat"], Count: 3},
		{ID: world.ItemIDs["gold_ingot"], Count: 2},
		{ID: world.ItemIDs["pumpkin_seeds"], Count: 3},
	}
	fields, ok := s.blockEntitySaveMap(d, pos)
	if !ok || fields["LootTable"] != nil || fields["LootTableSeed"] != nil || fields["TransferCooldown"] != int32(0) || !reflect.DeepEqual(fields["Items"], itemsNBT(want)) {
		t.Fatalf("unpacked record %#v", fields)
	}
	// Unpacking alone leaves the previous record on disk.
	checkSealed(restart(s), 2)
	// A later edit in the same chunk saves the generated items.
	d.w.SetBlock(world.Pos{X: 2, Y: 0, Z: 1}, world.Stone)
	s = restart(s)
	if after, _ := s.blockEntitySaveMap(s.dims[dimOverworld], pos); !reflect.DeepEqual(fields, after) {
		t.Fatalf("unpacked after second restart %#v", after)
	}
}
