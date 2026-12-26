package server

import "mc-go/internal/world"

// Command slot writes are observed by the menu on the player's next tick,
// including while world simulation is frozen. Keep the pre-write value so
// repeated writes in one tick coalesce and a net no-op stays silent.
type menuCommandUpdates struct {
	slots                         map[int]ItemStack
	furnaceCook, furnaceCookTotal int32
	hasFurnaceCook                bool
	hasFurnaceCookTotal           bool
}

// Caller holds the window lock. Remember only the value visible
// before the first write in this player frame.
func (w *openWindow) pendingMenuEdits() *menuCommandUpdates {
	if w.commandUpdates == nil {
		w.commandUpdates = &menuCommandUpdates{slots: make(map[int]ItemStack)}
	}
	return w.commandUpdates
}

func (u *menuCommandUpdates) remember(slot int, old ItemStack) {
	if _, ok := u.slots[slot]; !ok {
		u.slots[slot] = old
	}
}

func menuRemoteStackEqual(a, b ItemStack) bool {
	// Bundle selection is client interaction state, not BundleContents equality.
	a.BundleSelected, b.BundleSelected = 0, 0
	return a.Count == b.Count && equipMatch(a, b)
}

func (s *Server) queueMenuCommandSlot(d *dimension, pos world.Pos, slot int, old ItemStack, cookTotal int32) {
	s.queueMenuBlockSlot(d, pos, slot, old, cookTotal, nil)
}

func (s *Server) queueMenuBlockSlot(d *dimension, pos world.Pos, slot int, old ItemStack, cookTotal int32, exclude *Session) {
	s.sessions.Range(func(_, value any) bool {
		sess := value.(*Session)
		if sess == exclude {
			return true
		}
		sess.windowMu.Lock()
		w := sess.window
		if w != nil && w.dim == d && w.ender == nil && w.crafterPreview == nil && w.lecternView == nil {
			mapped, matches := w.blockMenuSlot(pos, slot)
			if !matches || mapped >= w.containerSize() {
				sess.windowMu.Unlock()
				return true
			}
			slot := mapped
			pending := w.pendingMenuEdits()
			pending.remember(slot, old)
			if w.furnace != nil && !pending.hasFurnaceCookTotal {
				pending.hasFurnaceCookTotal = true
				pending.furnaceCookTotal = cookTotal
			}
		}
		sess.windowMu.Unlock()
		return true
	})
}

func (s *Server) flushMenuCommandUpdates(sess *Session) {
	sess.windowMu.Lock()
	w := sess.window
	if w != nil && w.lecternView != nil {
		sess.windowMu.Unlock()
		s.flushLecternMenu(sess, w)
		return
	}
	if w != nil && w.crafterPreview != nil {
		sess.windowMu.Unlock()
		s.sendContainerMenuSlots(sess, w, s.refreshCrafterPreview(w))
		return
	}
	if w == nil || w.commandUpdates == nil {
		sess.windowMu.Unlock()
		return
	}
	pending := w.commandUpdates
	w.commandUpdates = nil
	sess.windowMu.Unlock()
	var changed []int
	// Menu broadcasts visit slots in their stable menu order.
	for slot := 0; slot < w.menuSize(); slot++ {
		old, ok := pending.slots[slot]
		if ok && !menuRemoteStackEqual(old, gestureSlotStack(sess, w, slot)) {
			changed = append(changed, slot)
		}
	}
	if len(changed) > 0 {
		// A passive slot update has no click prediction to correct.
		// On 26.2 even an occupied cursor stays silent for this viewer.
		if sess.ver.Protocol == ProtocolVersion {
			s.sendContainerMenuSlots(sess, w, changed)
		} else {
			s.syncContainerMenuSlots(sess, w, changed)
		}
	}
	if pending.hasFurnaceCook || pending.hasFurnaceCookTotal {
		w.dim.furnaces.mu.Lock()
		spent, total := w.furnace.cook, w.furnace.cookTotal
		w.dim.furnaces.mu.Unlock()
		if pending.hasFurnaceCook && spent != pending.furnaceCook {
			s.sendContainerProperty(sess, w.id, 2, spent)
		}
		if pending.hasFurnaceCookTotal && total != pending.furnaceCookTotal {
			s.sendContainerProperty(sess, w.id, 3, total)
		}
	}
}
