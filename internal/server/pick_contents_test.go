package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestPickMatchingContents(t *testing.T) {
	makeBox := func(n int32) ItemStack {
		var inner, outer [shulkerSlots]ItemStack
		inner[3] = ItemStack{ID: world.ItemIDs["diamond"], Count: n}
		outer[14] = ItemStack{ID: world.ItemIDs["shulker_box"], Count: 1, Contents: &inner}
		return ItemStack{ID: world.ItemIDs["barrel"], Count: 1, Contents: &outer, Name: "Stored"}
	}
	want, existing := makeBox(3), makeBox(3)
	existing.Count = 7
	existing.Contents[14].patchOrder = "changed"
	if !samePickItem(want, existing) {
		t.Fatal("matching nested contents did not select an existing stack")
	}
	if samePickItem(want, makeBox(4)) {
		t.Fatal("ignored nested count")
	}
	moved := makeBox(3)
	moved.Contents[5], moved.Contents[14] = moved.Contents[14], ItemStack{}
	if samePickItem(want, moved) {
		t.Fatal("ignored stored slot")
	}
	named := makeBox(3)
	named.Name = "Other"
	if samePickItem(want, named) {
		t.Fatal("ignored custom name")
	}
	if samePickItem(want, ItemStack{}) || samePickItem(want, ItemStack{ID: want.ID, Count: 1, Name: want.Name}) {
		t.Fatal("matched an empty slot or a plain barrel")
	}
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "PickFilled", 0, 70, 0)
	p.setMode(GameModeSurvival)
	p.setStack(slotHotbarStart+1, makeBox(9))
	p.setStack(slotMainStart, existing)
	p.pickStack(want)
	if p.held.Load() != 0 || p.stackAt(slotHotbarStart) != existing || !p.stackAt(slotMainStart).Empty() {
		t.Fatal("matching stored stack did not move to hotbar intact")
	}
	p.setMode(GameModeCreative)
	p.held.Store(5)
	p.pickStack(makeBox(3))
	if p.held.Load() != 0 || !p.stackAt(slotHotbarStart+5).Empty() {
		t.Fatal("creative pick duplicated a matching filled container")
	}
}
