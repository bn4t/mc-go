package server

import (
	"reflect"
	"testing"

	"mc-go/internal/world"
)

func TestStoragePlacementBoundToDestination(t *testing.T) {
	s := New("unused")
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	other := world.Pos{X: 9, Y: -60, Z: 8}
	for _, x := range []string{"8", "9"} {
		s.runSetblock("", []string{x, "-60", "8", "hopper{}", "strict"})
	}
	raw, err := newItemBlockEntityData("minecraft:hopper", map[string]any{
		"x": int32(9), "y": int32(-60), "z": int32(8),
		"TransferCooldown": int32(21), "CustomName": "Inner", "lock": map[string]any{"items": "minecraft:stick"},
		"Items": itemsNBT([]ItemStack{{ID: world.ItemIDs["stone"], Count: 4}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	held := ItemStack{ID: world.ItemIDs["hopper"], Count: 1, BlockEntityData: raw, Contents: new([shulkerSlots]ItemStack)}
	held.Contents[4] = ItemStack{ID: world.ItemIDs["coal"], Count: 3}
	held.Contents[5] = ItemStack{ID: world.ItemIDs["diamond"], Count: 2}
	saved := itemNBT(held)
	if !s.applyPlacedStorage(d, pos, d.w.GetBlock(pos), held) {
		t.Fatal("hopper skipped")
	}
	h := s.hopperAt(d, pos)
	if h.cooldown != 21 || !h.slots[0].Empty() || h.slots[4] != held.Contents[4] || d.beNames[pos] != nil || d.beLocks[pos] != nil {
		t.Fatalf("unexpected hopper %v", h.cooldown)
	}
	if entry := s.hopperAt(d, other); entry.cooldown != hopperFreshCooldown || !entry.slots[0].Empty() {
		t.Fatal("typed data redirected placement")
	}
	h.slots[4].Count--
	if !reflect.DeepEqual(itemNBT(held), saved) {
		t.Fatal("creative source mutated")
	}
	held.BlockEntityData.Type = "minecraft:furnace"
	h.cooldown = 7
	if !s.applyPlacedStorage(d, pos, d.w.GetBlock(pos), held) || h.cooldown != 7 {
		t.Fatal("wrong block entity supplied settings")
	}
	s.runSetblock("", []string{"8", "-60", "8", "command_block{}", "strict"})
	if s.applyPlacedStorage(d, pos, d.w.GetBlock(pos), held) {
		t.Fatal("storage path accepted a controller")
	}
}
