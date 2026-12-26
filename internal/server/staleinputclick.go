package server

// A stale primary click can still change the cartography input.
func (s *Server) handleStaleInputPickup(sess *Session, w *openWindow, revision int32, slot int16, button byte, mode int32) bool {
	if mode != 0 || button != 0 || revision < 0 || revision > 32767 {
		return false
	}
	if w.kind != menuCartographyTable || w.container == nil || slot != cartographyAdditional {
		return false
	}
	sess.windowMu.Lock()
	stale := sess.window == w && sess.windowState != revision
	sess.windowMu.Unlock()
	if !stale || sess.dead || sess.mode() == GameModeSpectator || !blockMenuStillValid(sess, w) {
		return false
	}

	s.pickupContainerSlot(sess, w.container.spec, int(slot), button, sess.carriedBuffer())
	var touched []int
	s.cartographySync(sess, w, &touched)

	sess.windowMu.Lock()
	if sess.window != w {
		sess.windowMu.Unlock()
		return true
	}
	sess.windowState = (sess.windowState + 1) & 32767
	sess.windowMu.Unlock()
	s.sendContainerMenuContent(sess)
	return true
}
