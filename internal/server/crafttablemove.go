package server

// Crafting menu slots 10..45 correspond to inventory slots 9..44.
const tableStorageStart = craftTableGridOff + craftTableGrid
const tableSlotOffset = tableStorageStart - slotMainStart

func tableMove(slot int, mode int32) bool {
	return slot >= 0 && slot < craftTableSlots && mode >= 0 && mode <= 4
}

func (s *Server) publishTablePreview(sess *Session, w *openWindow) {
	s.refreshTableResult(sess, w.craft)
	s.sendContainerMenuSlots(sess, w, []int{craftTableResult})
}

// Process the move against the server's current grid. Stale clicks still
// perform the move and receive a complete menu after the result previews.
func (s *Server) clickCraftingMove(sess *Session, w *openWindow, st int32, slot int, button byte, mode int32, prediction *containerClickPrediction) {
	if slot < 0 || slot >= craftTableSlots || sess.dead || sess.mode() == GameModeSpectator || !blockMenuStillValid(sess, w) {
		return
	}
	sess.windowMu.Lock()
	stale := st != sess.windowState
	sess.windowMu.Unlock()
	var touched []int
	switch {
	case mode == 3:
		if clone, ok := creativeClone(sess, sess.carriedBuffer(), sess.craftMenuStack(w.craft, slot), button); ok {
			s.setCarriedLocked(sess, clone)
		}
	case (mode == 0 || mode == 1) && button > 1:
		// A rejected click can still carry predictions.
	case slot == craftTableResult:
		s.moveTableResult(sess, w, button, mode, &touched)
	case mode == 1:
		s.shiftTableInput(sess, w, slot, &touched)
	default:
		touched = s.moveTableCell(sess, w, slot, button, mode)
	}
	s.finishTableClick(sess, w, touched, prediction, stale)
}

func (s *Server) finishTableClick(sess *Session, w *openWindow, touched []int, prediction *containerClickPrediction, stale bool) {
	if stale {
		sess.windowMu.Lock()
		state := sess.windowState
		sess.windowMu.Unlock()
		s.resyncClickWindow(sess, w, state)
		return
	}
	s.reconcileContainerClick(sess, w, touched, prediction)
}

// The grid publishes a preview on assignment, including a swap of
// equal ingredients. Removing a last item publishes a second preview.
func (s *Server) moveTableCell(sess *Session, w *openWindow, slot int, button byte, mode int32) []int {
	old := sess.craftMenuStack(w.craft, slot)
	cur := sess.carriedBuffer()
	var changes menuGestureChanges
	switch mode {
	case 0:
		cursor, placed := sess.pickupInventoryCell(w, slot, button, cur, old)
		if menuRemoteStackEqual(placed, old) {
			return nil
		}
		s.setCarriedLocked(sess, cursor)
		s.gestureSetSlot(sess, w, slot, placed, &changes)
		if slot < tableStorageStart && placed.Empty() {
			s.publishTablePreview(sess, w)
		}
	case 2:
		hand, ok := inventorySwapSlot(button)
		if !ok || slot == int(hand)+tableSlotOffset {
			return nil
		}
		incoming := sess.stackAt(hand)
		if incoming.Empty() && old.Empty() {
			return nil
		}
		sess.setStack(hand, old)
		sess.setCraftMenuStack(w.craft, slot, incoming)
		if slot < tableStorageStart {
			s.publishTablePreview(sess, w)
		}
		if !menuRemoteStackEqual(old, incoming) {
			changes.slots = append(changes.slots, slot)
			if hand != slotOffhand {
				changes.slots = append(changes.slots, int(hand)+tableSlotOffset)
			}
		}
	case 4:
		if !cur.Empty() || old.Empty() {
			return nil
		}
		count := old.Count
		if button == 0 {
			count = 1
		}
		if out := s.gestureTakeSlot(sess, w, slot, count, count, &changes); !out.Empty() {
			s.throwPlayerStack(sess, out)
		}
	}
	return changes.slots
}

// The output scans the hotbar and main inventory in reverse. Returning
// ingredients use the opposite direction. Both merge before filling holes.
func (sess *Session) moveTableStorage(it ItemStack, first, last int, touched *[]int) ItemStack {
	return sess.moveMenuStorage(it, first, last, tableStorageStart, touched)
}

// Convert inventory indices back to a menu's main rows and hotbar.
func (sess *Session) moveMenuStorage(it ItemStack, first, last, base int, touched *[]int) ItemStack {
	var changed []int
	sess.invMu.Lock()
	rest := sess.movePlayerStackLocked(it, first, last, &changed)
	sess.invMu.Unlock()
	for _, slot := range changed {
		*touched = append(*touched, slot-slotMainStart+base)
	}
	return rest
}

// A remainder displaced by a stacked input follows ordinary pickup
// priority. Report the final merged stacks once in the open menu.
func (s *Server) returnTableRemainder(sess *Session, it ItemStack, touched *[]int) {
	sess.invMu.Lock()
	rest, changed := sess.mergePickupStackLocked(it)
	sess.invMu.Unlock()
	for _, u := range changed {
		if u.slot != slotOffhand {
			*touched = append(*touched, int(u.slot)+tableSlotOffset)
		}
	}
	if !rest.Empty() {
		s.tossMenuRemainder(sess, rest)
	}
}

func (s *Server) moveTableResult(sess *Session, w *openWindow, button byte, mode int32, touched *[]int) {
	first := w.craft.slots[craftTableResult].ID
	for range maxStack {
		out := w.craft.slots[craftTableResult]
		if out.Empty() || out.ID != first {
			return
		}
		credit := out.Count
		var overflow ItemStack
		switch mode {
		case 0:
			cur := sess.carriedBuffer()
			if button > 1 || !cur.Empty() && (!cur.Stackable(out) || out.Count > cur.stackLimit()-cur.Count) {
				return
			}
			s.cartographyApplyPost(sess, &out)
			if cur.Empty() {
				credit = emptyCursorCraftCredit(credit, button)
				cur = out
			} else {
				cur.Count += out.Count
			}
			s.setCarriedLocked(sess, cur)
		case 1:
			// A Shift-click processes a preview before testing room.
			// With no room the processed map remains in the result slot.
			preview := out
			s.cartographyApplyPost(sess, &out)
			overflow = sess.moveTableStorage(out, slotOffhand-1, slotMainStart, touched)
			credit -= overflow.Count
			if credit == 0 {
				if preview.MapPost != 0 {
					w.craft.slots[craftTableResult] = out
					*touched = append(*touched, craftTableResult)
				}
				return
			}
			// A successful quick craft processes the original preview again.
			// The inventory keeps the first ID. Both maps enter saved data.
			if preview.MapPost != 0 {
				s.cartographyApplyPost(sess, &preview)
			}
		case 2:
			hand, ok := inventorySwapSlot(button)
			if !ok || !sess.stackAt(hand).Empty() {
				return
			}
			s.cartographyApplyPost(sess, &out)
			sess.setStack(hand, out)
			if hand != slotOffhand {
				*touched = append(*touched, int(hand)+tableSlotOffset)
			}
		case 4:
			if button > 1 || !sess.carriedBuffer().Empty() {
				return
			}
			if button == 0 {
				credit = 1
			}
			s.cartographyApplyPost(sess, &out)
		default:
			return
		}
		// A right click or single throw takes the whole output but grants
		// credit only for the amount requested by the gesture.
		sess.addItemStat(statCrafted, out.ID, credit)
		s.consumeTableRecipe(sess, w, touched)
		if !overflow.Empty() {
			s.tossMenuRemainder(sess, overflow)
		}
		if mode == 4 {
			s.throwPlayerStack(sess, out)
		}
		if mode != 1 && !(mode == 4 && button == 1) {
			return
		}
	}
}

func (s *Server) shiftTableInput(sess *Session, w *openWindow, slot int, touched *[]int) {
	stack := sess.craftMenuStack(w.craft, slot)
	if stack.Empty() {
		return
	}
	rest := stack
	if slot < tableStorageStart {
		rest = sess.moveTableStorage(stack, slotMainStart, slotOffhand-1, touched)
	} else {
		// Merge into the grid before using its first empty cell. Updating
		// the count in place does not replace a cell or publish a preview.
		for i := 1; i < tableStorageStart && !rest.Empty(); i++ {
			dest := &w.craft.slots[i]
			if !dest.Stackable(rest) {
				continue
			}
			n := min(rest.Count, dest.stackLimit()-dest.Count)
			if n <= 0 {
				continue
			}
			dest.Count += n
			rest.Count -= n
			*touched = append(*touched, i)
		}
		for i := 1; i < tableStorageStart && !rest.Empty(); i++ {
			if w.craft.slots[i].Empty() {
				w.craft.slots[i] = rest
				*touched = append(*touched, i)
				rest = ItemStack{}
				s.publishTablePreview(sess, w)
				break
			}
		}
		if rest.Count == stack.Count {
			first, last := slotMainStart, slotHotbarStart-1
			if slot < tableSlotOffset+slotHotbarStart {
				first, last = slotHotbarStart, slotOffhand-1
			}
			rest = sess.moveTableStorage(stack, first, last, touched)
		}
	}
	if rest.Count == stack.Count {
		return
	}
	if rest.Empty() {
		rest = ItemStack{}
	}
	sess.setCraftMenuStack(w.craft, slot, rest)
	*touched = append(*touched, slot)
	if slot < tableStorageStart && rest.Empty() {
		s.publishTablePreview(sess, w)
	}
}
