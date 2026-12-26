package server

import "mc-go/internal/protocol"

// quickCraft tracks a single menu's drag gesture. The simulation owner
// handles click packets; a menu change or any intervening click retires it.
// Measured with javap25 on AbstractContainerMenu's quick-craft operations.
type quickCraft struct {
	menu   int32
	kind   byte
	active bool
	slots  []int
}

// handleQuickCraftPacket intercepts drag gestures before ordinary click
// handlers reject the outside-slot start/end markers. Storage and crafting
// menus share distribution; other action menus retain their own click paths.
func (s *Server) handleQuickCraftPacket(sess *Session, p protocol.Packet, stale bool) bool {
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
	if e != nil {
		return false
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	current := int32(0)
	if w != nil {
		current = w.id
	}
	q := &sess.quickCraft
	if q.active && q.menu != current {
		*q = quickCraft{}
	}
	if mode != 5 {
		if q.active {
			*q = quickCraft{}
			// Interrupting a drag cancels it without applying the new
			// gesture. The cursor can still need a correction.
			if w != nil && w.craft != nil && win == current && sess.ver.Protocol == ProtocolVersion {
				if prediction, ok := sess.readClickPrediction(r, true); ok {
					s.reconcileContainerClick(sess, w, nil, &prediction)
				}
			}
			return true
		}
		return false
	}
	if win != current {
		return true
	}
	merchant := w != nil && w.merchant != nil && sess.ver.Protocol == ProtocolVersion
	prediction, ok := sess.readClickPrediction(r, w == nil || w.craft != nil || w.crafterPreview != nil || w.mount != nil || merchant)
	if !ok {
		return true
	}
	if win == 0 {
		if st != sess.invState.Load() {
			_ = s.sendContainerContent(sess)
			return true
		}
	} else if !s.checkClickState(sess, w, st) {
		return true
	}
	// Merchant menus support drag placement independently of pickup-all
	// and bundle overrides. Keep the result read-only during distribution.
	if !merchant && !gestureMenuSupported(w) {
		*q = quickCraft{}
		return true
	}
	changes := menuGestureChanges{staleTable: stale && w != nil && w.craft != nil}
	var previews []ItemStack
	player := w == nil && sess.ver.Protocol == ProtocolVersion
	if player {
		// Every phase carries a cursor prediction. Only the final
		// distribution can publish intermediate crafting previews.
		defer func() {
			s.syncPlayerPickup(sess, changes.slots, &prediction, stale, previews...)
		}()
	} else if prediction.slots != nil {
		// Drag start and slot selection can predict changes too.
		defer s.gestureSync(sess, w, &changes, &prediction)
	}
	cur := sess.carriedBuffer()
	if cur.Empty() {
		*q = quickCraft{}
		return true
	}
	phase := button & 3
	if phase == 0 {
		if q.active {
			*q = quickCraft{}
			return true
		}
		kind := (button >> 2) & 3
		if kind > 2 || kind == 2 && sess.mode() != 1 {
			*q = quickCraft{}
			return true
		}
		*q = quickCraft{menu: win, kind: kind, active: true}
		return true
	}
	if !q.active {
		return true
	}
	get := func(sl int) ItemStack { return gestureSlotStack(sess, w, sl) }
	put := func(sl int, it ItemStack) {
		if player && sl >= slotCraftStart && sl < slotArmorStart {
			sess.invMu.Lock()
			sess.inv[sl] = it
			previews = append(previews, sess.refreshPlayerCraftLocked())
			sess.invMu.Unlock()
			changes.slots = append(changes.slots, sl)
			return
		}
		s.gestureSetSlot(sess, w, sl, it, &changes)
		if merchant && sl < merchantResult {
			if e, ok := s.entities.GetPtr(w.merchant.entID); ok && e.trading == w.merchant {
				s.merchantFeedback(e)
			}
		}
	}
	accepts := func(sl int) bool {
		return (!merchant || sl != merchantResult) && gestureSlotMayPlace(sess, w, sl, cur)
	}
	limit := func(sl int) int32 { return gestureSlotMax(w, sl, cur) }
	eligible := func(sl int) bool {
		if !accepts(sl) {
			return false
		}
		it := get(sl)
		return it.Empty() || it.Stackable(cur) && it.Count <= cur.stackLimit()
	}
	if phase == 1 {
		sl := int(slot)
		if !eligible(sl) || q.kind != 2 && cur.Count <= int32(len(q.slots)) {
			return true
		}
		for _, old := range q.slots {
			if old == sl {
				return true
			}
		}
		q.slots = append(q.slots, sl)
		return true
	}
	if phase != 2 {
		*q = quickCraft{}
		return true
	}
	slots, kind := q.slots, q.kind
	*q = quickCraft{}
	share := cur.Count
	if len(slots) > 1 && kind == 0 {
		share = cur.Count / int32(len(slots))
	}
	if kind == 1 {
		share = 1
	}
	if kind == 2 {
		share = cur.stackLimit()
	}
	// Vanilla delegates a single selected cell to ordinary pickup. Its
	// creative middle-button pickup is inert, even in creative mode.
	if len(slots) == 1 && kind == 2 {
		return true
	}
	remaining := cur.Count
	for _, sl := range slots {
		if !eligible(sl) || kind != 2 && cur.Count < int32(len(slots)) {
			continue
		}
		old := get(sl)
		count := old.Count + share
		if cap := limit(sl); count > cap {
			count = cap
		}
		added := count - old.Count
		if added <= 0 {
			continue
		}
		put(sl, cur.withCount(count))
		remaining -= added
	}
	if len(changes.slots) == 0 {
		return true
	}
	if merchant {
		// The preview depends on the final pair. Avoid reporting an
		// intermediate result for the first of two payment placements.
		if e, ok := s.entities.GetPtr(w.merchant.entID); ok && !e.Dying {
			u := merchantMove{sess: sess, w: w}
			u.preview(e)
			changes.slots = append(changes.slots, u.changed()...)
		}
	}
	if remaining <= 0 {
		cur = ItemStack{}
	} else {
		cur.Count = remaining
	}
	s.setCarriedLocked(sess, cur)
	if prediction.slots == nil {
		s.gestureSync(sess, w, &changes, nil)
	}
	return true
}
