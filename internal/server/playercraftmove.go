package server

// Move through an inclusive range of storage slots, merging before
// filling empty slots. Only crafted results use a descending range.
// Caller holds invMu.
func (sess *Session) movePlayerStackLocked(stack ItemStack, first, last int, touched *[]int) ItemStack {
	if stack.Empty() {
		return ItemStack{}
	}
	step := 1
	if first > last {
		step = -1
	}
	limit := maxStackOfID(stack.ID)
	for _, merge := range []bool{true, false} {
		for slot := first; slot != last+step; slot += step {
			dst := &sess.inv[slot]
			if merge {
				if !dst.Stackable(stack) || dst.Count >= limit {
					continue
				}
			} else if !dst.Empty() {
				continue
			} else {
				*dst = stack.withCount(0)
			}
			n := min(stack.Count, limit-dst.Count)
			dst.Count += n
			stack.Count -= n
			*touched = append(*touched, slot)
			if stack.Empty() {
				return ItemStack{}
			}
		}
	}
	return stack
}

// An empty equipment slot takes one item first. A stackable wearable
// can then move the rest of its stack to the other storage section.
func (sess *Session) shiftPlayerSlotLocked(slot int, touched *[]int) []ItemStack {
	source := sess.inv[slot]
	if source.Empty() {
		return nil
	}
	rest := source
	first, last := slotMainStart, slotOffhand-1
	if slot >= slotMainStart && slot < slotOffhand {
		name, _ := itemNameOf(source.ID)
		if equip, ok := dispenseEquipSlot[name]; ok {
			target := slotArmorStart + int(equipHelmet-equip)
			if equip == equipOffHand {
				target = slotOffhand
			}
			if sess.inv[target].Empty() {
				sess.inv[target] = source.withCount(1)
				*touched = append(*touched, target)
				rest.Count--
			}
		}
		if slot < slotHotbarStart {
			first = slotHotbarStart
		} else {
			last = slotHotbarStart - 1
		}
	}
	rest = sess.movePlayerStackLocked(rest, first, last, touched)
	if rest.Count == source.Count {
		return nil
	}
	sess.inv[slot] = rest
	*touched = append(*touched, slot)
	// Only emptying an ingredient cell publishes a preview.
	if slot < slotArmorStart && rest.Empty() {
		return []ItemStack{sess.refreshPlayerCraftLocked()}
	}
	return nil
}

// A result shift-click repeats while the same output is available. The
// cursor is independent of the move, even if it already holds an item.
func (s *Server) quickMovePlayerSlot(sess *Session, slot int, prediction *containerClickPrediction, stale bool) {
	var touched []int
	sess.invMu.Lock()
	if slot != slotCraftResult {
		previews := sess.shiftPlayerSlotLocked(slot, &touched)
		sess.invMu.Unlock()
		s.syncPlayerPickup(sess, touched, prediction, stale, previews...)
		return
	}
	first := sess.inv[slotCraftResult].ID
	for range maxStack {
		out := sess.inv[slotCraftResult]
		if out.Empty() || out.ID != first {
			break
		}
		grid := sess.playerCraftGridLocked()
		if grid[0].Empty() && grid[1].Empty() && grid[3].Empty() && grid[4].Empty() {
			break
		}
		rest := sess.movePlayerStackLocked(out, slotOffhand-1, slotMainStart, &touched)
		moved := out.Count - rest.Count
		if moved == 0 {
			break
		}
		sess.addItemStat(statCrafted, out.ID, moved)
		take := sess.consumePlayerRecipeLocked(grid, true)
		touched = append(touched, take.inputs...)
		sess.invMu.Unlock()
		for _, preview := range take.previews {
			s.sendPlayerPickupSlot(sess, slotCraftResult, preview)
		}
		s.placeCraftLeftovers(sess, take.leftovers)
		if !rest.Empty() {
			s.tossMenuRemainder(sess, rest)
		}
		sess.invMu.Lock()
	}
	sess.invMu.Unlock()
	s.syncPlayerPickup(sess, touched, prediction, stale)
}
