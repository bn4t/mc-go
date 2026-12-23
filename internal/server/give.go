package server

import "math/bits"

// The 776 client sees a separate toss for each maximum-size portion of
// a grant. Only a fully consumed portion forces an immediate menu update.
func (s *Server) giveStack(sess *Session, stack ItemStack) {
	remainder, updates := sess.mergePickupStack(stack)
	if len(updates) > 0 {
		var changed uint64
		for _, u := range updates {
			changed |= 1 << u.slot
		}
		sess.pendingGiveSlots.Or(changed)
		s.fireInventoryChanged(sess)
	}

	visual := remainder.Empty() || sess.mode() == GameModeCreative
	if visual {
		remainder = stack.withCount(1)
	}
	drop := s.newPlayerToss(sess, remainder)
	if visual {
		drop.FakeItem = true
	} else {
		drop.PickupDelay = 0
		drop.Owner, drop.HasOwner = sess.getUUID(), true
	}
	s.entities.Spawn(drop)
	s.broadcastEntitySpawn(nil, *drop)
	if !visual {
		return
	}
	x, y, z, _, _, _ := sess.Pos()
	draw := func() float32 { return float32(s.rng.next()>>40) / (1 << 24) }
	pitch := ((draw()-draw())*.7 + 1) * 2
	body := registeredSoundBody(soundEventIDs["entity.item.pickup"], 7, x, y, z, .2, pitch, int64(s.rng.next()))
	s.broadcastPositionedSound(sess.dimName(), x, y, z, .2, body, nil)
	s.flushGiveSlots(sess)
}

// A partial insertion with a real remainder is visible on the next
// player pass. Read live values in menu order, coalescing repeated writes.
func (s *Server) flushGiveSlots(sess *Session) {
	if sess.pendingGiveSlots.Load() == 0 {
		return
	}
	pending := sess.pendingGiveSlots.Swap(0)
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	var touched []int
	for ; pending != 0; pending &= pending - 1 {
		slot := int16(bits.TrailingZeros64(pending))
		if w != nil {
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
}
