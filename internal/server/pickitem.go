package server

// Selecting an existing item compares components independently of the
// top-level count. A filled box can be picked again even if it cannot
// merge. Counts and positions of items inside it still matter.
func samePickItem(want, candidate ItemStack) bool {
	if want.Empty() || candidate.Empty() || want.ID != candidate.ID {
		return false
	}
	candidate.Count = want.Count
	return pickStackEqual(want, candidate)
}

func pickStackEqual(a, b ItemStack) bool {
	if a.ExtraContents != b.ExtraContents {
		if a.ExtraContents == nil || b.ExtraContents == nil || len(*a.ExtraContents) != len(*b.ExtraContents) {
			return false
		}
		for slot, child := range *a.ExtraContents {
			if other, ok := (*b.ExtraContents)[slot]; !ok || !pickStackEqual(child, other) {
				return false
			}
		}
		a.ExtraContents, b.ExtraContents = nil, nil
	}
	left, right := a.Contents, b.Contents
	if left == right {
		return menuRemoteStackEqual(a, b)
	}
	if left == nil || right == nil {
		return false
	}
	a.Contents, b.Contents = nil, nil
	if !menuRemoteStackEqual(a, b) {
		return false
	}
	for slot := range left {
		if !pickStackEqual(left[slot], right[slot]) {
			return false
		}
	}
	return true
}

// pickItem selects a plain item of the given type.
func (sess *Session) pickItem(itemID int32) {
	sess.pickStack(ItemStack{ID: itemID, Count: 1})
}

// pickStack selects an existing identical stack, moves a main-inventory
// stack to a suitable hotbar slot, or creates it for creative players. Measured
// on 26.2 ServerGamePacketListenerImpl.tryPickItem and Inventory's pick helpers:
// selection searches hotbar before main inventory, empty hotbar slots wrap from
// the current selection, then unenchanted slots are preferred. The cursor is
// independent of this operation.
func (sess *Session) pickStack(target ItemStack) {
	if target.Empty() {
		return
	}
	sess.invMu.Lock()
	selected := sess.held.Load()
	found := int16(-1)
	for i := int16(0); i < 36; i++ {
		slot := i
		if i < 9 {
			slot = slotHotbarStart + i
		}
		match := samePickItem(target, sess.inv[slot])
		if sess.ver.Protocol != ProtocolVersion {
			match = target.Stackable(sess.inv[slot])
		}
		if match {
			found = slot
			break
		}
	}
	before := map[int16]ItemStack{}
	if found >= slotHotbarStart {
		selected = int32(found - slotHotbarStart)
	} else if found >= 0 || sess.mode() == GameModeCreative {
		suitable := selected
		emptyFound := false
		for i := int32(0); i < 9; i++ {
			h := (selected + i) % 9
			if sess.inv[slotHotbarStart+h].Empty() {
				suitable = h
				emptyFound = true
				break
			}
		}
		if !emptyFound {
			for i := int32(0); i < 9; i++ {
				h := (selected + i) % 9
				if sess.inv[slotHotbarStart+h].Ench == "" {
					suitable = h
					break
				}
			}
		}
		selected = suitable
		dest := int16(slotHotbarStart + selected)
		old := sess.inv[dest]
		if found >= 0 {
			before[found] = sess.inv[found]
			sess.inv[dest], sess.inv[found] = sess.inv[found], old
		} else {
			if !old.Empty() {
				for i := int16(slotMainStart); i < slotHotbarStart; i++ {
					if sess.inv[i].Empty() {
						sess.inv[i] = old
						before[i] = ItemStack{}
						break
					}
				}
			}
			sess.inv[dest] = target
		}
		before[dest] = old
	}
	sess.invMu.Unlock()
	sess.selectHotbar(selected)
	sess.publishPickSlots(before)
}

// While a screen is open, the player inventory and screen each retain
// their own last sent values. A pick always refreshes window zero, even
// when it only selects a slot. The screen catches up on the player tick.
func (sess *Session) playerSlotSnapshot() map[int16]ItemStack {
	sess.invMu.RLock()
	defer sess.invMu.RUnlock()
	slots := make(map[int16]ItemStack)
	for slot := int16(0); slot < slotCount; slot++ {
		if !sess.inv[slot].Empty() {
			slots[slot] = sess.inv[slot]
		}
	}
	return slots
}

func (sess *Session) publishPickSlots(before map[int16]ItemStack) {
	var current map[int16]ItemStack
	if sess.ver.Protocol == ProtocolVersion {
		sess.windowMu.Lock()
		if w := sess.window; w != nil {
			var pending uint64
			for slot, old := range before {
				if i := menuSlotForInventory(w, slot); i >= 0 && i < w.menuSize() {
					if w.pendingPicks == nil {
						w.pendingPicks = make(map[int16]ItemStack)
					}
					if _, seen := w.pendingPicks[slot]; !seen {
						w.pendingPicks[slot] = old
					}
					pending |= 1 << slot
				}
			}
			sess.pendingInventoryChanges.Or(pending)
			current = sess.playerSlotSnapshot()
			before, w.playerView = w.playerView, current
			// Hidden command writes are now visible in the player window.
			w.hiddenInventory = nil
		}
		sess.windowMu.Unlock()
	}
	for slot := int16(0); slot < slotCount; slot++ {
		old, changed := before[slot]
		if !changed && current == nil {
			continue
		}
		it := current[slot]
		if current == nil {
			it = sess.stackAt(slot)
		}
		if menuRemoteStackEqual(old, it) {
			continue
		}
		if sess.ver.Protocol == ProtocolVersion {
			sess.invState.Store((sess.invState.Load() + 1) & 32767)
		}
		_ = sess.server.sendContainerSlot(sess, slot, it)
	}
}
