package server

import (
	"slices"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestPackCargoCells(t *testing.T) {
	s := simulationTestServer(t)
	diamond, _ := world.ItemID("diamond")
	stick, _ := world.ItemID("stick")
	apple, _ := world.ItemID("apple")
	for _, kind := range []string{"donkey", "mule", "llama", "trader_llama"} {
		e := s.entities.Spawn(&Entity{Type: mustEntityType(kind), Dim: dimOverworld, Living: true, Health: 15, Tamed: true, HasChest: true})
		for strength := 1; strength <= 5; strength++ {
			size := 15
			if llamaDecorTypes[kind] {
				size = 3 * strength
			}
			save := entitySaveMap(e, 0, s.entities).m
			save["Strength"] = int32(strength)
			save["Items"] = nbt.List{Elem: nbt.TagCompound, Items: []any{
				itemNBTSlotted(ItemStack{ID: diamond, Count: 1}, 0),
				itemNBTSlotted(ItemStack{ID: stick, Count: 3}, 1),
				itemNBTSlotted(ItemStack{ID: apple, Count: 7}, int8(size-1)),
				itemNBTSlotted(ItemStack{ID: stick, Count: 19}, int8(size)),
			}}
			s.applyEntitySave(e, save)
			want := make([]ItemStack, size)
			want[0] = ItemStack{ID: diamond, Count: 1}
			want[1] = ItemStack{ID: stick, Count: 3}
			want[size-1] = ItemStack{ID: apple, Count: 7}
			if !slices.Equal(want, e.MountInv) || !mountMenuStack(e, 0).Empty() || !mountMenuStack(e, 1).Empty() {
				t.Fatalf("%s strength %d saved cargo populated wrong cells", kind, strength)
			}
			if _, stale := e.ExtraNBT["Items"]; stale {
				t.Fatal("raw Items can overwrite menu edits")
			}
			for i, item := range want {
				if mountMenuStack(e, i+2) != item {
					t.Fatalf("%s slot %d", kind, i)
				}
			}
			setMountMenuStack(e, 3, ItemStack{})
			out := entitySaveMap(e, 0, s.entities).m
			want[1] = ItemStack{}
			got := make([]ItemStack, size)
			itemsInto(out["Items"], got)
			if !slices.Equal(want, got) {
				t.Fatalf("%s: stale or shifted cargo %+v", kind, out["Items"])
			}
			delete(out, "Items")
			s.applyEntitySave(e, out)
			if !slices.Equal(e.MountInv, want) {
				t.Fatalf("%s discarded retained contents after removing the list", kind)
			}
			delete(out, "ChestedHorse")
			s.applyEntitySave(e, out)
			if e.HasChest || len(e.MountInv) != 0 {
				t.Fatalf("%s retained chest after removal", kind)
			}
			e.HasChest = true
		}
	}
}

func TestPackCargoNative(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.SetFrozen(true)
	e, ok := s.summonMob(s.dims[dimOverworld], "donkey", 1.5, 0, 1.5, true)
	if !ok {
		t.Fatal("missing donkey")
	}
	e.HasChest = true
	e.Tamed = true
	sid, _ := world.ItemID("saddle")
	e.SaddleItem = ItemStack{ID: sid, Count: 1, RepairCost: 4}
	e.MountInv = make([]ItemStack, 15)
	id, _ := world.ItemID("diamond_pickaxe")
	setMountMenuStack(e, 2, ItemStack{ID: id, Count: 1, Damage: 18})
	id, _ = world.ItemID("emerald")
	setMountMenuStack(e, 16, ItemStack{ID: id, Count: 3})
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	if err := cold.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	for _, animal := range cold.entities.All() {
		if animal.UUID != e.UUID {
			continue
		}
		if !animal.HasChest || !animal.Tamed || animal.SaddleItem != e.SaddleItem || !slices.Equal(e.MountInv, animal.MountInv) {
			t.Fatalf("loaded donkey tamed=%t chest=%t cells=%d first=%+v last=%+v", animal.Tamed, animal.HasChest, len(animal.MountInv), mountMenuStack(&animal, 2), mountMenuStack(&animal, 16))
		}
		return
	}
	t.Fatal("missing donkey after restart")
}
