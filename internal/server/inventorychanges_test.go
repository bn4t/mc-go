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
