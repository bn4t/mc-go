package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestFurnaceInputIdentity(t *testing.T) {
	f := &furnaceData{kind: menuSmoker, burn: 18, burnTotal: 20, cook: 13, cookTotal: 42}
	beef := ItemStack{ID: world.ItemIDs["beef"], Count: 1}
	f.slots[0] = beef
	f.writeSlot(0, beef.withCount(3))
	f.writeSlot(1, ItemStack{ID: world.ItemIDs["coal"], Count: 1})
	f.writeSlot(2, ItemStack{})
	if got := f.properties(); got != [4]int32{18, 20, 13, 42} {
		t.Fatalf("count or other slot changed timers: %v", got)
	}
	named := beef
	named.Limits.MaxStackSize = 12
	f.writeSlot(0, named)
	if got := f.properties(); got != [4]int32{18, 20, 0, 100} {
		t.Fatalf("new components retained progress: %v", got)
	}
	f.cook = 17
	f.cookTotal = 23
	f.writeSlot(0, named.withCount(2))
	if got := f.properties(); got != [4]int32{18, 20, 17, 23} {
		t.Fatalf("equal components reset progress: %v", got)
	}
	for range 2 {
		f.cook = 13
		f.cookTotal = 42
		f.writeSlot(0, ItemStack{})
		if got := f.properties(); got != [4]int32{18, 20, 0, 200} {
			t.Fatalf("empty input: %v", got)
		}
	}
}

func TestFurnaceAutomationSlots(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 1, Y: 70, Z: 3}
	d.w.SetBlock(pos, world.BlockStateMust("furnace"))
	f := s.furnaceAt(d, pos)
	w := &openWindow{dim: d, pos: pos, kind: f.kind, furnace: f}
	s.sessions.Store(1, &Session{window: w})
	defer s.sessions.Delete(1)
	bucket := ItemStack{ID: world.ItemIDs["bucket"], Count: 1}
	glass := ItemStack{ID: world.ItemIDs["glass"], Count: 1}
	moving := bucket
	if !s.insertFurnaceStack(d, pos, false, &moving) || !moving.Empty() {
		t.Fatal("first bucket refused")
	}
	moving = bucket
	if s.insertFurnaceStack(d, pos, false, &moving) || moving != bucket {
		t.Fatal("second bucket merged")
	}
	if w.commandUpdates == nil || len(w.commandUpdates.slots) != 1 || w.commandUpdates.slots[furnaceFuel] != (ItemStack{}) {
		t.Fatal("missing pre-transfer fuel slot")
	}
	w.commandUpdates = nil
	f.slots[furnaceOutput] = glass
	if !s.pullFurnaceItem(d, pos, func(it ItemStack) bool { return it == bucket }) ||
		f.slots[furnaceOutput] != glass || !f.slots[furnaceFuel].Empty() {
		t.Fatal("full result destination blocked bucket return")
	}
	if w.commandUpdates == nil || w.commandUpdates.slots[furnaceFuel] != bucket {
		t.Fatal("bucket removal not visible")
	}
	moving = bucket
	s.insertFurnaceStack(d, pos, false, &moving)
	if !s.pullFurnaceItem(d, pos, func(ItemStack) bool { return true }) ||
		!f.slots[furnaceOutput].Empty() || f.slots[furnaceFuel] != bucket {
		t.Fatal("hopper did not prefer result")
	}
	if w.commandUpdates.slots[furnaceOutput] != glass || w.commandUpdates.slots[furnaceFuel] != bucket {
		t.Fatal("original values lost between transfers")
	}
}
