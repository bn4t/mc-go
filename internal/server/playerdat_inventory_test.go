package server

import (
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestPlayerInventoryNativeOrder(t *testing.T) {
	// An older player file may list main inventory entries first. Decode
	// using each item's Slot and verify a rewrite in native index order.
	stone := world.ItemIDs["stone"]
	old := nbt.List{Elem: nbt.TagCompound}
	for i := 35; i >= 0; i-- {
		old.Items = append(old.Items, itemNBTSlotted(ItemStack{ID: stone, Count: int32(i + 1)}, int8(i)))
	}
	p := playerFromDat(map[string]any{"Inventory": old})
	for _, i := range []int{slotCraftResult, slotCraftStart, slotArmorStart, slotOffhand} {
		p.Inv[i] = ItemStack{ID: stone, Count: 64}
	}
	inv := playerDatCompound(p)["Inventory"].(nbt.List)
	if inv.Elem != nbt.TagCompound || len(inv.Items) != 36 {
		t.Fatalf("inventory tag %d, entries %d", inv.Elem, len(inv.Items))
	}
	for i, item := range inv.Items {
		entry := item.(map[string]any)
		if entry["Slot"] != int8(i) || entry["count"] != int32(i+1) || entry["id"] != "minecraft:stone" {
			t.Fatalf("inventory row %d = %v", i, entry)
		}
	}
	empty := playerDatCompound(playerPersist{})["Inventory"].(nbt.List)
	if empty.Elem != 0 || len(empty.Items) != 0 {
		t.Fatalf("empty inventory = %#v", empty)
	}
}
