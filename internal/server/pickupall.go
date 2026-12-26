package server

import "mc-go/internal/protocol"

// handlePickupAllPacket collects matching stacks for double-click (mode6).
// Measured with JDK25 javap AbstractContainerMenu PICKUP_ALL: collection
// starts only on an empty cell, visits partial stacks before full stacks,
// and reverses each scan for any nonzero button. Crafting result containers
// explicitly opt out. The wire differential pins both scan directions.
func (s *Server) handlePickupAllPacket(sess *Session, p protocol.Packet, stale bool) bool {
	r := protocol.NewPacketReader(p.Data)
	win, e := r.VarInt()
	if e != nil {
		return false
	}
	st, e := r.VarInt()
	if e != nil {
		return false
	}
	slot, e := r.Short()
	if e != nil {
		return false
	}
	button, e := r.Byte()
	if e != nil {
		return false
	}
	mode, e := r.VarInt()
	if e != nil || mode != 6 {
		return false
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	current := int32(0)
	if w != nil {
		current = w.id
	}
	if win != current {
		return true
	}
	// Other action menus require their own on-take callbacks. Keep their
	// existing dispatch until those callbacks join this adapter.
	if !gestureMenuSupported(w) {
		return false
	}
	prediction, ok := sess.readClickPrediction(r, w == nil || w.craft != nil || w.crafterPreview != nil || w.mount != nil)
	if !ok {
		return true
	}
	size := slotCount
	if w != nil {
		size = w.menuSize()
	}
	validSlot := slot >= 0 && int(slot) < size
	staleChest := false
	if w == nil {
		if st != sess.invState.Load() {
			_ = s.sendContainerContent(sess)
			return true
		}
	} else if sess.ver.Protocol == ProtocolVersion && w.chest != nil && w.chestOther == nil && w.chestBlockName == "chest" &&
		validSlot && !sess.dead && sess.mode() != GameModeSpectator {
		sess.windowMu.Lock()
		staleChest = st != sess.windowState
		sess.windowMu.Unlock()
	} else if !s.checkClickState(sess, w, st) {
		return true
	}
	if !validSlot {
		return true
	}
	changes := menuGestureChanges{staleTable: stale && w != nil && w.craft != nil}
	var previews []ItemStack
	player := w == nil && sess.ver.Protocol == ProtocolVersion
	if player {
		defer func() {
			s.syncPlayerPickup(sess, changes.slots, &prediction, stale, previews...)
		}()
	} else if prediction.slots != nil {
		defer s.gestureSync(sess, w, &changes, &prediction)
	}
	if staleChest {
		if !chestMenuStillValid(sess, w) {
			s.checkClickState(sess, w, st)
			return true
		}
		// A valid stale collect uses the live slots and cursor, then
		// reconciles the clicker's projection with one full snapshot.
		defer s.resyncChestCollect(sess, w)
	}
	get := func(sl int) ItemStack { return gestureSlotStack(sess, w, sl) }
	cur := sess.carriedBuffer()
	if cur.Empty() || !get(int(slot)).Empty() && gestureSlotMayPickup(sess, w, int(slot)) {
		return true
	}
	limit := cur.stackLimit()
	for pass := 0; pass < 2 && cur.Count < limit; pass++ {
		for n := 0; n < size && cur.Count < limit; n++ {
			sl := n
			if button != 0 {
				sl = size - 1 - n
			}
			if !gestureSlotMayCollect(sess, w, sl) {
				continue
			}
			it := get(sl)
			if it.Empty() || !it.Stackable(cur) || pass == 0 && it.Count == it.stackLimit() {
				continue
			}
			taken := s.gestureTakeSlot(sess, w, sl, it.Count, limit-cur.Count, &changes)
			cur.Count += taken.Count
			if player && !taken.Empty() && sl >= slotCraftStart && sl < slotArmorStart {
				sess.invMu.Lock()
				previews = append(previews, sess.playerInputPreviewsLocked(sl)...)
				sess.invMu.Unlock()
			}
		}
	}
	if len(changes.slots) == 0 {
		return true
	}
	s.setCarriedLocked(sess, cur)
	if !staleChest && prediction.slots == nil {
		s.gestureSync(sess, w, &changes, nil)
	}
	return true
}

func (s *Server) resyncChestCollect(sess *Session, w *openWindow) {
	sess.windowMu.Lock()
	if sess.window != w {
		sess.windowMu.Unlock()
		return
	}
	sess.windowState = (sess.windowState + 1) & 32767
	// The snapshot also publishes every pending block-slot change to
	// this viewer. Other viewers keep their own queued replacements.
	w.commandUpdates = nil
	sess.windowMu.Unlock()
	s.sendChestContent(sess)
}
