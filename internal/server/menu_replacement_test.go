package server

import (
	"slices"
	"testing"

	"mc-go/internal/world"
)

func TestPaidMenuReplacement(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	a := placeSession(t, s, "Reopen", 6.5, 4, 8.5)
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	containerPlace(t, s, "beacon", pos)
	s.openContainer(a, pos)
	old := a.window
	if old == nil || old.id != 1 {
		t.Fatal("expected first beacon window")
	}
	for len(a.sendCh) > 0 {
		<-a.sendCh
	}
	old.container.slots[0] = ItemStack{ID: world.ItemIDs["diamond"], Count: 1}
	stack := ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 4}
	a.carriedMuSet(stack)
	a.pendingInventoryChanges.Store(1 << slotOffhand)
	s.openContainer(a, pos)
	if a.window == nil || a.window == old || a.window.id != 2 || !a.window.container.slots[0].Empty() || !old.container.slots[0].Empty() {
		t.Fatal("replacement retained the payment or first window")
	}
	if !a.carriedBuffer().Empty() || a.stackAt(slotHotbarStart) != stack || a.pendingInventoryChanges.Load() != 1<<slotOffhand {
		t.Fatalf("cursor=%v hotbar=%v pending=%b", a.carriedBuffer(), a.stackAt(slotHotbarStart), a.pendingInventoryChanges.Load())
	}
	var ids []int32
	for len(a.sendCh) > 0 {
		pkt := <-a.sendCh
		switch pkt.id {
		case IDPlayContainerClose, IDPlaySetPlayerInventory, IDPlayOpenScreen, IDPlayContainerContent, IDPlayContainerSlot:
			ids = append(ids, pkt.id)
			if pkt.id == IDPlayContainerClose && !slices.Equal(pkt.data, []byte{1}) {
				t.Fatalf("wrong close %x", pkt.data)
			}
		}
	}
	if !slices.Equal(ids, []int32{IDPlayContainerClose, IDPlaySetPlayerInventory, IDPlayOpenScreen, IDPlayContainerContent}) {
		t.Fatalf("replacement packets %x", ids)
	}
	if s.retireMenu(a, old) || a.window == nil || a.window.id != 2 {
		t.Fatal("stale close affected the replacement")
	}
}
