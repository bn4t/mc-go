package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestFurnaceShiftTargets(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "ShiftFirst", 7, 70, 9)
	d := p.dimension()
	pos := world.Pos{X: 7, Y: 70, Z: 8}
	d.w.SetBlock(pos, world.BlockStateMust("furnace"))
	f := s.furnaceAt(d, pos)
	w := &openWindow{id: 4, kind: f.kind, furnace: f, dim: d, pos: pos}
	p.window = w
	logs := ItemStack{ID: world.ItemIDs["oak_log"], Count: 4}
	f.slots[0] = logs.withCount(62)
	f.slots[1] = logs
	f.cook, f.cookTotal = 13, 42
	p.inv[slotHotbarStart] = logs
	shift := func(slot int) []int {
		var changes menuGestureChanges
		s.shiftFurnaceSlot(p, w, slot, &changes)
		return changes.slots
	}
	if len(shift(30)) != 2 || f.slots[0].Count != 64 || f.slots[1] != logs || p.inv[slotHotbarStart].Count != 2 || f.cook != 13 || f.cookTotal != 42 {
		t.Fatal("log shift did not stop at the input limit")
	}
	if len(shift(30)) != 0 || f.slots[1] != logs || p.inv[slotHotbarStart].Count != 2 {
		t.Fatal("blocked smeltable item reached the fuel slot")
	}
	if len(shift(1)) != 2 || p.inv[slotHotbarStart].Count != 6 || !f.slots[1].Empty() {
		t.Fatal("matching stack skipped")
	}
	p.inv[slotHotbarStart] = ItemStack{}
	if len(shift(0)) != 2 || p.inv[slotMainStart].Count != 64 || f.cook != 0 || f.cookTotal != 200 {
		t.Fatal("wrong input return order or timer")
	}
	f.slots[2] = ItemStack{ID: world.ItemIDs["charcoal"], Count: 3}
	if len(shift(2)) != 2 || p.inv[slotOffhand-1].Count != 3 {
		t.Fatal("wrong result return order")
	}
}

func TestFurnacePredictionCorrections(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "PredictKiln", 7, 70, 9)
	d := p.dimension()
	pos := world.Pos{X: 7, Y: 70, Z: 8}
	d.w.SetBlock(pos, world.BlockStateMust("smoker"))
	f := s.furnaceAt(d, pos)
	w := &openWindow{id: 2, kind: f.kind, furnace: f, dim: d, pos: pos}
	p.window = w
	p.windowState = 32767
	p.inv[slotHotbarStart] = ItemStack{ID: world.ItemIDs["coal"], Count: 5}
	prediction := containerClickPrediction{slots: map[int]hashedSlotPrediction{
		30: {}, 1: {id: world.ItemIDs["coal"], count: 5, present: true},
	}}
	s.clickFurnace(p, w, 30, 0, 1, &prediction)
	if p.windowState != 32767 || len(p.sendCh) != 0 || f.slots[1].Count != 5 {
		t.Fatal("correct prediction echoed or move refused")
	}
	// The clicked input is empty. A false prediction for an untouched
	// slot still requires one authoritative correction.
	prediction = containerClickPrediction{slots: map[int]hashedSlotPrediction{1: {}}}
	s.clickFurnace(p, w, 0, 0, 0, &prediction)
	if p.windowState != 0 || len(p.sendCh) != 1 {
		t.Fatalf("got %d packets, state %d", len(p.sendCh), p.windowState)
	}
	pkt := materializeOutboundPacket(t, p, <-p.sendCh)
	if pkt.id != IDPlayContainerSlot || string(pkt.data) != "\x02\x00\x00\x01\x05\x9c\x07\x00\x00" {
		t.Fatalf("bad correction %x=%x", pkt.id, pkt.data)
	}
}
