package server

import "math/bits"

// Bits below slotCount use the player menu's slot numbers. The cursor
// follows those slots on the wire and consumes no window state.
const inventoryCursorChange uint64 = 1 << slotCount

// Closing window zero returns the cursor before the individual crafting
// inputs. The preview is derived, so it is cleared without granting it.
func (s *Server) closePlayerInventory(sess *Session) {
	sess.invMu.Lock()
	cursor := sess.carried
	sess.carried = ItemStack{}
	var inputs [4]ItemStack
	var changed uint64
	for slot := slotCraftResult; slot < slotArmorStart; slot++ {
		stack := sess.inv[slot]
		if stack.Empty() {
			continue
		}
		if slot != slotCraftResult {
			inputs[slot-slotCraftStart] = stack
		}
		changed |= 1 << slot
		sess.inv[slot] = ItemStack{}
	}
	sess.invMu.Unlock()
	if !cursor.Empty() {
		changed |= inventoryCursorChange | s.placeBackInInventory(sess, cursor)
	}
	for _, input := range inputs {
		if !input.Empty() {
			changed |= s.placeBackInInventory(sess, input)
		}
	}
	if changed != 0 {
		sess.pendingInventoryChanges.Or(changed)
	}
}

// Publish live values once in menu order after immediate per-stack
// return packets, or when a successful grant or pickup forces a broadcast.
func (s *Server) flushInventoryChanges(sess *Session) {
	if sess.pendingInventoryChanges.Load() == 0 {
		return
	}
	sess.invMu.Lock()
	pending := sess.pendingInventoryChanges.Swap(0)
	previous := sess.pendingRecipeSlots
	sess.pendingRecipeSlots = nil
	sess.invMu.Unlock()
	sess.windowMu.Lock()
	w := sess.window
	var picks map[int16]ItemStack
	if w != nil {
		picks, w.pendingPicks = w.pendingPicks, nil
	}
	sess.windowMu.Unlock()
	cursor := pending&inventoryCursorChange != 0
	pending &^= inventoryCursorChange
	var touched []int
	for ; pending != 0; pending &= pending - 1 {
		slot := int16(bits.TrailingZeros64(pending))
		if old, ok := previous[slot]; ok && menuRemoteStackEqual(old, sess.stackAt(slot)) {
			continue
		}
		if w != nil {
			if old, picked := picks[slot]; picked && menuRemoteStackEqual(old, sess.stackAt(slot)) {
				continue
			}
			if i := menuSlotForInventory(w, slot); i >= 0 && i < w.menuSize() {
				touched = append(touched, i)
			}
			continue
		}
		sess.invState.Store((sess.invState.Load() + 1) & 32767)
		_ = s.sendContainerSlot(sess, slot, sess.stackAt(slot))
	}
	if len(touched) > 0 {
		s.sendContainerMenuSlots(sess, w, touched)
	}
	if cursor && w == nil {
		_ = s.sendCarriedItem(sess, sess.carriedBuffer())
	}
}
