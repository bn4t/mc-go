package server

import "mc-go/internal/protocol"

// Cargo and trade windows follow the player's reach even when the
// world is frozen.
func (s *Server) validateEntityMenu(sess *Session) {
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	if w == nil {
		return
	}
	if w.vehicle != nil && !s.vehicleCargoValid(sess, w) || w.merchant != nil && s.merchantForMenu(sess, w) == nil {
		s.retireMenu(sess, w)
	}
}

// A forced close precedes every returned item. A client close
// removes the menu without a close packet.
func (s *Server) retireMenu(sess *Session, w *openWindow) bool {
	sess.windowMu.Lock()
	if sess.window != w {
		sess.windowMu.Unlock()
		return false
	}
	sess.window = nil
	sess.windowMu.Unlock()
	sess.quickCraft = quickCraft{}
	var packet protocol.Buffer
	packet.VarInt(w.id)
	_ = sess.write(sess.ids().PlayContainerClose, packet.Bytes())
	s.menuRemoved(sess, w, false)
	return true
}

// Starting another trade can replace a different kind of menu, and
// opening another menu can interrupt a trade. The new content packet
// already includes any returned items in storage and the hotbar.
func (s *Server) replaceMenu(sess *Session, w *openWindow) {
	if !s.retireMenu(sess, w) {
		return
	}
	const storage = (1 << slotOffhand) - (1 << slotMainStart)
	sess.pendingInventoryChanges.And(^uint64(storage))
}

// Removing a player retires both its persistent inventory crafting grid
// and any open menu. This happens on disconnect or old-player removal at
// respawn, before the position changes; death itself leaves the menu live.
func (s *Server) removePlayerMenus(sess *Session) {
	for slot := int16(slotCraftStart); slot < slotCraftStart+4; slot++ {
		st := sess.stackAt(slot)
		sess.setStack(slot, ItemStack{})
		s.dropMenuItem(sess, st)
	}
	sess.setStack(slotCraftResult, ItemStack{})
	sess.windowMu.Lock()
	w := sess.window
	sess.window = nil
	sess.windowMu.Unlock()
	sess.quickCraft = quickCraft{}
	if w != nil {
		s.menuRemoved(sess, w, true)
	} else {
		s.dropCarried(sess)
	}
}
