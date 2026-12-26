package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestBackgroundInventorySnapshot(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "MapView", .5, 70, .5)
	p.invState.Store(32767)
	p.carried = ItemStack{ID: world.ItemIDs["stone"], Count: 3}
	p.pendingInventoryChanges.Store(1 << slotHotbarStart)
	p.pendingRecipeSlots = map[int16]ItemStack{slotHotbarStart: p.carried}
	// The first snapshot runs behind another menu. Only the second
	// owns the active cursor and settles pending inventory updates.
	for i, active := range []bool{false, true} {
		if err := s.refreshPlayerInventory(p, active); err != nil {
			t.Fatal(err)
		}
		if len(p.sendCh) != 1 {
			t.Fatalf("active=%v: got %d packets", active, len(p.sendCh))
		}
		pkt := materializeOutboundPacket(t, p, <-p.sendCh)
		want := append([]byte{0, byte(i), slotCount}, make([]byte, slotCount)...)
		if active {
			want = append(want, 3, 1, 0, 0)
		} else {
			want = append(want, 0)
		}
		if pkt.id != IDPlayContainerContent || !bytes.Equal(pkt.data, want) {
			t.Fatalf("active=%v: %#x %x, want snapshot %x", active, pkt.id, pkt.data, want)
		}
		if p.invState.Load() != int32(i) || p.carried.Count != 3 {
			t.Fatalf("active=%v: revision %d cursor %+v", active, p.invState.Load(), p.carried)
		}
		if active {
			if p.pendingInventoryChanges.Load() != 0 || p.pendingRecipeSlots != nil {
				t.Fatal("active refresh kept pending changes")
			}
		} else if p.pendingInventoryChanges.Load() != 1<<slotHotbarStart || p.pendingRecipeSlots[slotHotbarStart].Count != 3 {
			t.Fatal("background refresh lost pending changes")
		}
	}
}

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
