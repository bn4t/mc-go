package server

import (
	"slices"

	"mc-go/internal/protocol"
)

func (s *Server) handlePlayerPickup776(sess *Session, slot int16, button byte, mode int32, r *protocol.PacketReader, stale bool) bool {
	if slot < 0 || slot >= slotCount || mode < 0 || mode > 4 {
		return false
	}
	prediction, ok := sess.readClickPrediction(r, true)
	if !ok {
		return true
	}
	if mode == 3 {
		// A Creative clone copies the preview too, without taking it.
		sess.invMu.Lock()
		if clone, ok := creativeClone(sess, sess.carried, sess.inv[slot], button); ok {
			sess.carried = clone
		}
		sess.invMu.Unlock()
		s.syncPlayerPickup(sess, nil, &prediction, stale)
		return true
	}
	var touched []int
	var previews []ItemStack
	if (mode <= 1 && button > 1) || !gestureSlotMayPickup(sess, nil, int(slot)) {
		// Rejected gestures can still carry predictions to correct.
		s.syncPlayerPickup(sess, nil, &prediction, stale)
		return true
	}
	if mode == 4 {
		s.throwPlayerSlot(sess, int(slot), button, &prediction, stale)
		return true
	}
	if mode == 2 {
		s.swapPlayerSlot(sess, int(slot), button, &prediction, stale)
		return true
	}
	if mode == 1 {
		s.quickMovePlayerSlot(sess, int(slot), &prediction, stale)
		return true
	}
	if slot == slotCraftResult {
		take, _ := sess.takeCraftResult(true, button)
		s.syncPlayerPickup(sess, take.inputs, &prediction, stale, take.previews...)
		s.placeCraftLeftovers(sess, take.leftovers)
		return true
	}

	sess.invMu.Lock()
	old := sess.inv[slot]
	sess.carried, sess.inv[slot] = sess.pickupPlayerSlotLocked(int(slot), button)
	placed := sess.inv[slot]
	if !menuRemoteStackEqual(old, placed) {
		touched = []int{int(slot)}
		if slot >= slotCraftStart && slot < slotArmorStart {
			previews = sess.playerInputPreviewsLocked(int(slot))
		}
	}
	sess.invMu.Unlock()
	s.syncPlayerPickup(sess, touched, &prediction, stale, previews...)
	return true
}

// Picking up or throwing the last item in an ingredient slot
// publishes the resulting preview twice.
func (sess *Session) playerInputPreviewsLocked(slot int) []ItemStack {
	result := sess.refreshPlayerCraftLocked()
	if sess.inv[slot].Empty() {
		return []ItemStack{result, result}
	}
	return []ItemStack{result}
}

// Either button exchanges unlike stacks only when the entire cursor
// fits. An empty armor slot can instead take one from a larger stack.
func (sess *Session) pickupPlayerSlotLocked(slot int, button byte) (cursor, placed ItemStack) {
	return sess.pickupInventoryCell(nil, slot, button, sess.carried, sess.inv[slot])
}

// Share button, capacity and equipment checks across the player menu
// and the table. The caller owns the slot and carried-stack updates.
func (sess *Session) pickupInventoryCell(w *openWindow, slot int, button byte, cur, old ItemStack) (cursor, placed ItemStack) {
	if cur.Empty() {
		if button == 1 {
			return clickRight(cur, old, &containerSpec{}, slot)
		}
		return old, ItemStack{}
	}
	if !gestureSlotMayPlace(sess, w, slot, cur) {
		return cur, old
	}
	limit := gestureSlotMax(w, slot, cur)
	if !old.Empty() && !old.Stackable(cur) {
		if cur.Count > limit {
			return cur, old
		}
		return old, cur
	}
	n := min(cur.Count, limit-old.Count)
	if n <= 0 {
		return cur, old
	}
	if button == 1 {
		n = 1
	}
	placed = cur.withCount(old.Count + n)
	if cur.Count > n {
		cursor = cur.withCount(cur.Count - n)
	}
	return cursor, placed
}

// Crafting previews precede corrections, even when the preview stayed
// empty. A stale revision replaces the corrections with a full snapshot.
func (s *Server) syncPlayerPickup(sess *Session, touched []int, prediction *containerClickPrediction, stale bool, previews ...ItemStack) {
	for _, preview := range previews {
		s.sendPlayerPickupSlot(sess, slotCraftResult, preview)
	}
	if stale {
		s.resyncClickWindow(sess, nil, sess.invState.Load())
	} else {
		corrections := prediction.correctedSlots(sess, nil, touched)
		slices.Sort(corrections)
		for _, slot := range slices.Compact(corrections) {
			s.sendPlayerPickupSlot(sess, int16(slot), sess.stackAt(int16(slot)))
		}
		s.reconcileContainerCursor(sess, &prediction.cursor)
	}
}

func (s *Server) sendPlayerPickupSlot(sess *Session, slot int16, stack ItemStack) {
	sess.invState.Store((sess.invState.Load() + 1) & 32767)
	_ = s.sendContainerSlot(sess, slot, stack)
}
