package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestPickItemFullHotbarPreservesDisplacedStack(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Picker", 0, 70, 0)
	sess.setMode(GameModeCreative)
	dirt := world.ItemIDs["dirt"]
	stone := world.ItemIDs["stone"]
	for i := int16(0); i < 9; i++ {
		sess.setStack(slotHotbarStart+i, ItemStack{ID: dirt, Count: int32(i + 1), Ench: "unbreaking:1"})
	}
	sess.setStack(slotHotbarStart+7, ItemStack{ID: dirt, Count: 12})
	sess.held.Store(5)
	cursor := ItemStack{ID: dirt, Count: 42}
	sess.carriedMuSet(cursor)
	sess.pickItem(stone)
	if sess.held.Load() != 7 || sess.stackAt(slotHotbarStart+7) != (ItemStack{ID: stone, Count: 1}) {
		t.Fatal("did not prefer unenchanted slot")
	}
	if sess.stackAt(slotMainStart) != (ItemStack{ID: dirt, Count: 12}) {
		t.Fatal("displaced stack lost")
	}
	if sess.carriedBuffer() != cursor {
		t.Fatal("pick changed cursor")
	}
}

func TestPickMenuDeferredRevisions(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "PickRevisions", 2.5, 70, 3.5)
	sess.setMode(GameModeCreative)
	dirt := ItemStack{ID: world.ItemIDs["dirt"], Count: 5}
	gold := ItemStack{ID: world.ItemIDs["gold_block"], Count: 3}
	for slot := int16(slotHotbarStart); slot < slotOffhand; slot++ {
		sess.setStack(slot, ItemStack{ID: world.ItemIDs["stone"], Count: 1})
	}
	sess.setStack(slotHotbarStart, dirt)
	sess.setStack(slotMainStart, gold)
	w := &openWindow{id: 5, kind: menuGeneric9x3, chest: &chestData{}, dim: sess.dimension()}
	sess.initializeWindowLocked(w, 0)
	sess.windowState = 32767
	sess.invState.Store(32767)
	for len(sess.sendCh) > 0 {
		materializeOutboundPacket(t, sess, <-sess.sendCh)
	}
	packet := func(id int32, data []byte) {
		t.Helper()
		if len(sess.sendCh) == 0 {
			t.Fatalf("missing packet %x %x", id, data)
		}
		got := materializeOutboundPacket(t, sess, <-sess.sendCh)
		if got.id != id || !bytes.Equal(got.data, data) {
			t.Fatalf("got %x %x, want %x %x", got.id, got.data, id, data)
		}
	}
	slot := func(window, state int32, index int16, it ItemStack) {
		t.Helper()
		var b protocol.Buffer
		b.VarInt(window)
		b.VarInt(state)
		b.Short(index)
		b.VarInt(it.Count)
		b.VarInt(it.ID)
		b.VarInt(0)
		b.VarInt(0)
		packet(IDPlayContainerSlot, b.Bytes())
	}
	swap := func(rev int32, it, out ItemStack) {
		t.Helper()
		sess.pickItem(it.ID)
		packet(IDPlaySetHeldItemCB, []byte{0})
		slot(0, rev, 9, out)
		slot(0, rev+1, 36, it)
		if len(sess.sendCh) != 0 {
			t.Fatal("screen update before player tick")
		}
	}
	// Two swaps back to the original arrangement cancel for the viewer.
	swap(0, gold, dirt)
	swap(2, dirt, gold)
	s.flushInventoryChanges(sess)
	if len(sess.sendCh) != 0 || sess.windowState != 32767 {
		t.Fatal("net no-op changed the open menu")
	}
	swap(4, gold, dirt)
	s.flushInventoryChanges(sess)
	slot(5, 0, 27, dirt)
	slot(5, 1, 54, gold)
	s.flushInventoryChanges(sess)
	// Closing before the tick sends the remaining changes on window zero.
	swap(6, dirt, gold)
	sess.window = nil
	w.restoreCommandInventory(sess)
	s.flushInventoryChanges(sess)
	slot(0, 8, 9, gold)
	slot(0, 9, 36, dirt)
	if len(sess.sendCh) != 0 || sess.pendingInventoryChanges.Load() != 0 {
		t.Fatal("leftover pick updates")
	}
}
