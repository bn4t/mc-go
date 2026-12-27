package server

// The player can place arbitrary inputs by hand. Shift-click uses a
// recipe first, even for items that can also burn. Once it has chosen
// an input or fuel slot, a failed transfer stops there.
func (s *Server) shiftFurnaceSlot(sess *Session, w *openWindow, slot int, changes *menuGestureChanges) {
	src := sess.menuStack(slot)
	if src.Empty() {
		return
	}
	rest := src
	switch {
	case slot < furnaceSlots:
		first, last := slotMainStart, slotOffhand-1
		if slot == furnaceOutput {
			first, last = last, first
		}
		rest = sess.moveMenuStorage(src, first, last, furnaceSlots, &changes.slots)
	case furnaceAccepts(w.furnace, furnaceInput, src):
		rest = sess.addFurnaceStack(furnaceInput, src, changes)
	case isFuelItem(src.ID):
		rest = sess.addFurnaceStack(furnaceFuel, src, changes)
	case slot < furnaceSlots+27:
		rest = sess.moveMenuStorage(src, slotHotbarStart, slotOffhand-1, furnaceSlots, &changes.slots)
	default:
		rest = sess.moveMenuStorage(src, slotMainStart, slotHotbarStart-1, furnaceSlots, &changes.slots)
	}
	if rest.Count == src.Count {
		return
	}
	s.gestureSetSlot(sess, w, slot, rest, changes)
	if slot == furnaceOutput {
		s.furnaceOutputTaken(sess, w, src.withCount(src.Count-rest.Count))
		if rest.Empty() {
			// A completed quick move also settles the emptied result slot.
			// An explicit zero for air is visible in statistics and scores.
			sess.awardStat(statCrafted, 0, 0)
		}
	}
}

func (sess *Session) addFurnaceStack(slot int, src ItemStack, changes *menuGestureChanges) ItemStack {
	dst := sess.menuStack(slot)
	if insertStack(&dst, &src) {
		sess.setMenuStack(slot, dst)
		changes.slots = append(changes.slots, slot)
	}
	return src
}

func (s *Server) pickupFurnaceSlot(sess *Session, w *openWindow, slot int, button byte, changes *menuGestureChanges) {
	cur, old := sess.carriedBuffer(), sess.menuStack(slot)
	if cur.Empty() {
		n := old.Count
		if button == 1 {
			n = (n + 1) / 2
		}
		if taken := s.gestureTakeSlot(sess, w, slot, n, old.Count, changes); !taken.Empty() {
			s.setCarriedLocked(sess, taken)
		}
		return
	}
	if !gestureSlotMayPlace(sess, w, slot, cur) {
		// Either button can collect an entire matching result onto the
		// cursor. A partial merge into that cursor is refused.
		if old.Stackable(cur) {
			taken := s.gestureTakeSlot(sess, w, slot, old.Count, cur.stackLimit()-cur.Count, changes)
			if !taken.Empty() {
				s.setCarriedLocked(sess, cur.withCount(cur.Count+taken.Count))
			}
		}
		return
	}
	cursor, placed := sess.pickupInventoryCell(w, slot, button, cur, old)
	if !menuRemoteStackEqual(placed, old) {
		s.setCarriedLocked(sess, cursor)
		s.gestureSetSlot(sess, w, slot, placed, changes)
	}
}

// All three 776 furnace menus use the same slot and cursor predictions.
func (s *Server) clickFurnace(sess *Session, w *openWindow, slot int, button byte, mode int32, prediction *containerClickPrediction) {
	if s.handleOutsidePickup(sess, int16(slot), button, mode, &prediction.cursor) || slot < 0 || slot >= w.menuSize() {
		return
	}
	var changes menuGestureChanges
	switch mode {
	case 0:
		if button <= 1 {
			s.pickupFurnaceSlot(sess, w, slot, button, &changes)
		}
	case 1:
		if button <= 1 {
			s.shiftFurnaceSlot(sess, w, slot, &changes)
		}
	case 2:
		old := sess.menuStack(slot)
		changes.slots = s.typedMenuSwap(sess, w, slot, button)
		// Unlike a normal take, SWAP settles the recipes and experience
		// without incrementing the crafted count.
		if slot == furnaceOutput && !old.Empty() && sess.menuStack(slot).Empty() {
			old.Count = 0
			s.furnaceOutputTaken(sess, w, old)
		}
	case 3:
		if item, ok := creativeClone(sess, sess.carriedBuffer(), sess.menuStack(slot), button); ok {
			s.setCarriedLocked(sess, item)
		}
	case 4:
		if sess.carriedBuffer().Empty() {
			n := sess.menuStack(slot).Count
			if button == 0 {
				n = 1
			}
			if out := s.gestureTakeSlot(sess, w, slot, n, sess.menuStack(slot).Count, &changes); !out.Empty() {
				s.throwPlayerStack(sess, out)
			}
		}
	}
	s.reconcileContainerClick(sess, w, changes.slots, prediction)
}
