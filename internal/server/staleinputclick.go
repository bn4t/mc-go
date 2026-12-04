package server

// handleStaleInputPickup applies a 776 left click to a live crafting
// input or the cartography additional-input slot. The client receives one
// full reconciliation, preceded by the immediate crafting result after
// an input change.
func (s *Server) handleStaleInputPickup(sess *Session, w *openWindow, revision int32, slot int16, button byte, mode int32) bool {
	if mode != 0 || button != 0 || revision < 0 || revision > 32767 {
		return false
	}
	block := "crafting_table"
	if w.craft != nil {
		if slot < craftTableGridOff || slot >= craftTableGridOff+craftTableGrid {
			return false
		}
	} else if w.kind == menuCartographyTable && w.container != nil && slot == cartographyAdditional {
		block = "cartography_table"
	} else {
		return false
	}
	sess.windowMu.Lock()
	stale := sess.window == w && sess.windowState != revision
	sess.windowMu.Unlock()
	if !stale || sess.dead || sess.mode() == GameModeSpectator || !containerStillValid(sess, w.pos) {
		return false
	}
	dim := sess.dimension()
	if (w.dim != nil && w.dim != dim) || !isBlockNamed(dim.w.GetBlock(w.pos), block) {
		return false
	}

	var publishResult bool
	if w.craft != nil {
		publishResult = s.pickupCraftTableSlot(sess, w.craft, int(slot), button)
		if publishResult {
			s.refreshTableResult(sess, w.craft)
		}
	} else {
		s.pickupContainerSlot(sess, w.container.spec, int(slot), button, sess.carriedBuffer())
		var touched []int
		s.cartographySync(sess, w, &touched)
	}

	sess.windowMu.Lock()
	if sess.window != w {
		sess.windowMu.Unlock()
		return true
	}
	if publishResult {
		sess.windowState = (sess.windowState + 1) & 32767
		if s.sendWindowSlot(sess, w.id, sess.windowState, craftTableResult, w.craft.slots[craftTableResult]) != nil {
			sess.windowMu.Unlock()
			return true
		}
	}
	sess.windowState = (sess.windowState + 1) & 32767
	sess.windowMu.Unlock()
	if w.craft != nil {
		s.sendCraftTableContent(sess, w.craft)
	} else {
		s.sendContainerMenuContent(sess)
	}
	return true
}
