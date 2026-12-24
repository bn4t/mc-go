package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestClearInventoryPriorityAndRevision(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "CommandSlots", 2.5, 70, 3.5)
	for len(sess.sendCh) > 0 {
		<-sess.sendCh
	}
	wheat := ItemStack{ID: world.ItemIDs["wheat"], Count: 1}
	// Put equal stacks in the complete consumption order, including
	// equipment and cursor. The header of each trace is independent.
	order := []int16{36, 44, 9, 35, 8, 7, 6, 5, 45, 1, 4}
	for _, slot := range order {
		sess.inv[slot] = wheat
	}
	sess.carried = wheat
	sess.ender[0] = wheat
	// Finish the recipe notifications caused by the initial inventory
	// before recording only the commands below.
	s.fireInventoryChanged(sess)
	for len(sess.sendCh) > 0 {
		<-sess.sendCh
	}
	sess.invState.Store(32767)
	if count := s.clearPlayerInventory(sess, "wheat", 0); count != len(order)+1 {
		t.Fatalf("count-only found %d", count)
	}
	if count := s.clearPlayerInventory(sess, "wheat", 2); count != 2 {
		t.Fatalf("cleared %d", count)
	}
	for state, wantSlot := range []int16{0, 36, 44, 0} {
		if len(sess.sendCh) == 0 {
			t.Fatalf("missing slot %d", wantSlot)
		}
		p := materializeOutboundPacket(t, sess, <-sess.sendCh)
		r := protocol.NewPacketReader(p.data)
		w, e1 := r.VarInt()
		st, e2 := r.VarInt()
		slot, e3 := r.Short()
		n, e4 := r.VarInt()
		if p.id != IDPlayContainerSlot || e1 != nil || e2 != nil || e3 != nil || e4 != nil || w != 0 || st != int32(state) || slot != wantSlot || n != 0 || r.Remaining() != 0 {
			t.Fatalf("want empty slot %d at %d, got %x %x", wantSlot, state, p.id, p.data)
		}
	}
	if len(sess.sendCh) != 0 {
		t.Fatalf("%d extra packets", len(sess.sendCh))
	}
	for i := 2; i <= len(order); i++ {
		for j, slot := range order {
			if sess.inv[slot].Empty() != (j < i) {
				t.Fatalf("after %d, slot %d has %v", i, slot, sess.inv[slot])
			}
		}
		if sess.carried != wheat || sess.ender[0] != wheat {
			t.Fatalf("after %d, cursor or ender chest changed", i)
		}
		if count := s.clearPlayerInventory(sess, "wheat", 1); count != 1 {
			t.Fatalf("after %d cleared %d", i, count)
		}
	}
	if !sess.carried.Empty() || sess.ender[0] != wheat {
		t.Fatal("cursor and ender chest after last removal")
	}
}

func TestInventoryCommandHiddenChanges(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "CommandMenu", 2.5, 70, 3.5)
	for len(sess.sendCh) > 0 {
		<-sess.sendCh
	}
	w := &openWindow{id: 5, kind: menuGeneric9x3, dim: sess.dimension(), chest: &chestData{}}
	sess.window = w
	sess.windowState = 32767
	head := ItemStack{ID: world.ItemIDs["leather_helmet"], Count: 1}
	offhand := ItemStack{ID: world.ItemIDs["barrier"], Count: 3}
	s.writeEntitySlot(sess, itemSlotOffhand, offhand)
	s.writeEntitySlot(sess, itemSlotHead, head)
	s.writeEntitySlot(sess, itemSlotOffhand, ItemStack{})
	s.writeEntitySlot(sess, 200, offhand)
	// Granting an item can also unlock a recipe. No inventory packet is
	// allowed until a visible slot actually changes.
	for len(sess.sendCh) > 0 {
		pkt := materializeOutboundPacket(t, sess, <-sess.sendCh)
		if pkt.id != IDPlayRecipeBookAdd && pkt.id != IDPlayUpdateAdvance {
			t.Fatalf("invisible slot packet %#x %x", pkt.id, pkt.data)
		}
		t.Logf("unrelated inventory criterion packet %#x", pkt.id)
	}
	if sess.windowState != 32767 || sess.invState.Load() != 0 {
		t.Fatalf("invisible slot packets=%d revisions=%d/%d", len(sess.sendCh), sess.invState.Load(), sess.windowState)
	}
	s.writeEntitySlot(sess, 9, offhand)
	s.writeEntitySlot(sess, 9, offhand)
	if len(sess.sendCh) != 1 || sess.windowState != 0 || sess.invState.Load() != 0 {
		t.Fatalf("active menu packets=%d revisions=%d/%d", len(sess.sendCh), sess.invState.Load(), sess.windowState)
	}
	sess.window = nil
	w.restoreCommandInventory(sess)
	if mask := sess.pendingInventoryChanges.Load(); mask != 1<<slotArmorStart {
		t.Fatalf("hidden mask %x", mask)
	}
	s.flushInventoryChanges(sess)
	if len(sess.sendCh) != 2 || sess.invState.Load() != 1 {
		t.Fatalf("restored menu packets=%d revision=%d", len(sess.sendCh), sess.invState.Load())
	}
}
