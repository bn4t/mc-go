package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestPlayerInventoryCloseStateWrap(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "CloseWrap", .5, 70, .5)
	p.invState.Store(32766)
	p.inv[slotCraftStart+3] = ItemStack{ID: world.ItemIDs["stone"], Count: 4}
	p.carried = ItemStack{ID: world.ItemIDs["stone"], Count: 3}
	closeWindow := func() { s.handleCloseContainer(p, protocol.Packet{ID: IDPlayCloseContainerSB, Data: []byte{0}}) }
	closeWindow()
	closeWindow()
	if len(p.sendCh) != 2 || p.invState.Load() != 32766 {
		t.Fatalf("before player pass: %d packets, state %d", len(p.sendCh), p.invState.Load())
	}
	for _, n := range []byte{3, 7} {
		pkt := materializeOutboundPacket(t, p, <-p.sendCh)
		if pkt.id != IDPlaySetPlayerInventory || !bytes.Equal(pkt.data, []byte{0, n, 1, 0, 0}) {
			t.Fatalf("immediate return %#x %x", pkt.id, pkt.data)
		}
	}
	s.flushInventoryChanges(p)
	s.flushInventoryChanges(p)
	if len(p.sendCh) != 3 || p.invState.Load() != 0 {
		t.Fatalf("after two broadcasts: %d packets, state %d", len(p.sendCh), p.invState.Load())
	}
	for _, want := range []struct {
		id   int32
		data []byte
	}{
		{IDPlayContainerSlot, []byte{0, 0xff, 0xff, 1, 0, 4, 0}},
		{IDPlayContainerSlot, []byte{0, 0, 0, 36, 7, 1, 0, 0}},
		{IDPlaySetCarriedItem, []byte{0}},
	} {
		pkt := materializeOutboundPacket(t, p, <-p.sendCh)
		if pkt.id != want.id || !bytes.Equal(pkt.data, want.data) {
			t.Fatalf("broadcast %#x %x, want %#x %x", pkt.id, pkt.data, want.id, want.data)
		}
	}
}

func TestPlayerPickupPredictionStateWrap(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "SplitWrap", .5, 70, .5)
	p.invState.Store(32766)
	p.inv[slotCraftStart] = ItemStack{ID: world.ItemIDs["oak_planks"], Count: 2}
	p.inv[slotCraftResult] = ItemStack{ID: world.ItemIDs["oak_button"], Count: 1}
	s.routeClickContainer(p, clickPacket(t, p, slotCraftStart, 0, 0))
	if len(p.sendCh) != 4 || p.invState.Load() != 1 {
		t.Fatalf("full input pickup sent %d packets with final state %d", len(p.sendCh), p.invState.Load())
	}
	for _, body := range [][]byte{{0, 0xff, 0xff, 1, 0, 0, 0}, {0, 0, 0, 0, 0}, {0, 1, 0, 1, 0}} {
		pkt := materializeOutboundPacket(t, p, <-p.sendCh)
		if pkt.id != IDPlayContainerSlot || !bytes.Equal(pkt.data, body) {
			t.Fatalf("pickup slot %#x %x, want %x", pkt.id, pkt.data, body)
		}
	}
	pkt := materializeOutboundPacket(t, p, <-p.sendCh)
	if pkt.id != IDPlaySetCarriedItem || !bytes.Equal(pkt.data, []byte{2, 63, 0, 0}) {
		t.Fatalf("pickup cursor %#x %x", pkt.id, pkt.data)
	}
}
