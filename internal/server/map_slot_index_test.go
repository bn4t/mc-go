package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestMapInventoryIndex(t *testing.T) {
	s := &Server{}
	item := ItemStack{ID: world.ItemIDs["filled_map"], Count: 1, MapID: 1}
	var inv [slotCount]ItemStack
	for i := range inv {
		inv[i] = item
		want := uint64(0)
		if i >= slotArmorStart && i <= slotOffhand {
			want = 1 << i
		}
		if got := s.indexInventoryMaps(&inv); got != want {
			t.Fatalf("slot %d got %x want %x", i, got, want)
		}
		inv[i] = ItemStack{}
	}
	inv[slotArmorStart] = ItemStack{ID: item.ID, Count: 1}
	inv[slotHotbarStart] = ItemStack{ID: world.ItemIDs["stone"], Count: 1, MapID: 1}
	inv[slotOffhand] = ItemStack{ID: item.ID, MapID: 1}
	if got := s.indexInventoryMaps(&inv); got != 0 {
		t.Fatalf("invalid map slots %x", got)
	}
}

func TestMapInventoryHandAndWorldChanges(t *testing.T) {
	s, q := &Server{}, &Session{}
	item := ItemStack{ID: world.ItemIDs["filled_map"], Count: 1, MapID: 1}
	update := func() {
		t.Helper()
		if !q.refreshInventorySnapshot() {
			t.Fatal("expected inventory change")
		}
		q.invMapSlots = s.indexInventoryMaps(&q.invSnap)
		s.syncInventoryMaps(q)
	}
	q.setStack(slotHotbarStart+2, item)
	q.setStack(slotOffhand, item)
	update()
	if len(q.carriedMaps) != 0 {
		t.Fatal("unknown world map acquired a carrier")
	}
	if id := s.maps.create(dimOverworld, 0, 0); id != 0 {
		t.Fatal(id)
	}
	if q.refreshInventorySnapshot() {
		t.Fatal("map creation changed inventory")
	}
	s.syncInventoryMaps(q)
	first := q.carriedMaps[0]
	if first == nil || first.held != 1 {
		t.Fatal("offhand did not resolve a new world map")
	}
	first.fullSent = true
	q.held.Store(2)
	if q.refreshInventorySnapshot() {
		t.Fatal("hand selection changed inventory")
	}
	s.syncInventoryMaps(q)
	if first != q.carriedMaps[0] || first.held != 2 || !first.fullSent {
		t.Fatal("duplicate copy reset delivery")
	}
	q.setStack(slotOffhand, ItemStack{})
	q.setStack(slotHotbarStart+2, ItemStack{})
	// Until the next snapshot the mask still addresses the previous items.
	s.syncInventoryMaps(q)
	if first.held != 2 {
		t.Fatal("read live inventory through stale mask")
	}
	update()
	if len(q.carriedMaps) != 0 || q.invMapSlots != 0 {
		t.Fatal("last copy did not retire carrier")
	}
	q.setStack(slotHotbarStart+2, item)
	update()
	if v := q.carriedMaps[0]; v == nil || v == first || v.fullSent || v.held != 1 {
		t.Fatal("returning carrier retained delivery state")
	}
}
