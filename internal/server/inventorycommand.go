package server

// A command can visit slots in a different order from the menu broadcast.
// Cursor packets have no revision. Each crafting result refresh consumes
// a revision even if the resulting item is unchanged.
type inventoryCommandUpdates struct {
	slots    uint64
	hidden   map[int16]ItemStack
	cursor   bool
	previews []ItemStack
}

func (u *inventoryCommandUpdates) record(id int32, slot int16, old ItemStack) {
	if id == itemSlotCursor {
		u.cursor = true
		return
	}
	if slot < 0 {
		return
	}
	u.slots |= 1 << slot
	if slot < slotMainStart || slot == slotOffhand {
		if u.hidden == nil {
			u.hidden = make(map[int16]ItemStack)
		}
		u.hidden[slot] = old
	}
}

func (s *Server) publishCommandResult(sess *Session, result ItemStack) {
	sess.invState.Store((sess.invState.Load() + 1) & 32767)
	_ = s.sendContainerSlot(sess, slotCraftResult, result)
}

func (s *Server) broadcastCommandInventory(sess *Session, u inventoryCommandUpdates) {
	// A non-player menu does not show armor, offhand or the 2x2 grid.
	// Compare against the first value when the player menu becomes active.
	if len(u.hidden) > 0 {
		sess.windowMu.Lock()
		if w := sess.window; w != nil {
			for slot, old := range u.hidden {
				w.rememberHiddenSlot(slot, old)
			}
		}
		sess.windowMu.Unlock()
	}
	for _, result := range u.previews {
		s.publishCommandResult(sess, result)
	}
	sess.pendingInventoryChanges.Or(u.slots)
	s.flushInventoryChanges(sess)
	if u.cursor {
		_ = s.sendCarriedItem(sess, sess.carriedBuffer())
	}
}

// Offhand and other hidden slots retain the value last visible to the
// player. Multiple changes can cancel out before the window closes.
func (w *openWindow) rememberHiddenSlot(slot int16, old ItemStack) {
	if w.hiddenInventory == nil {
		w.hiddenInventory = make(map[int16]ItemStack)
	}
	if _, ok := w.hiddenInventory[slot]; !ok {
		w.hiddenInventory[slot] = old
	}
}

func (w *openWindow) restoreCommandInventory(sess *Session) {
	var changed uint64
	for slot, old := range w.hiddenInventory {
		if !menuRemoteStackEqual(old, sess.stackAt(slot)) {
			changed |= 1 << slot
		}
	}
	if changed != 0 {
		sess.pendingInventoryChanges.Or(changed)
	}
}

// /clear takes hotbar items before main storage, then worn items in
// boots-to-helmet order, offhand, body, saddle, the crafting inputs and cursor.
// The result slot is derived and cannot be consumed by this command.
func (s *Server) clearPlayerInventory(sess *Session, name string, limit int32) int {
	var updates inventoryCommandUpdates
	count := 0
	sess.invMu.Lock()
	visit := func(id int32) {
		if limit > 0 && count == int(limit) {
			return
		}
		stack, slot := sess.commandSlotLocked(id)
		if stack == nil || stack.Empty() {
			return
		}
		if name != "" {
			if got, ok := itemNameOf(stack.ID); !ok || got != name {
				return
			}
		}
		n := int(stack.Count)
		if limit > 0 {
			n = min(n, int(limit)-count)
		}
		count += n
		if limit == 0 {
			return
		}
		updates.record(id, slot, *stack)
		stack.Count -= int32(n)
		if stack.Empty() {
			*stack = ItemStack{}
			if slot >= slotCraftStart && slot < slotArmorStart {
				updates.previews = append(updates.previews, sess.refreshPlayerCraftLocked())
			}
		}
	}
	for id := int32(0); id <= 35; id++ {
		visit(id)
	}
	for id := int32(itemSlotFeet); id <= itemSlotHead; id++ {
		visit(id)
	}
	visit(itemSlotOffhand)
	visit(itemSlotBody)
	visit(itemSlotSaddle)
	for id := int32(500); id <= 503; id++ {
		visit(id)
	}
	visit(itemSlotCursor)
	result := sess.refreshPlayerCraftLocked()
	sess.invMu.Unlock()

	s.broadcastCommandInventory(sess, updates)
	// Even a count-only call or a miss ends with a fresh player preview.
	s.publishCommandResult(sess, result)
	if updates.slots>>slotArmorStart != 0 {
		s.fireInventoryChanged(sess)
	}
	return count
}
