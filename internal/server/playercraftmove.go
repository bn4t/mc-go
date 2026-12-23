package server

// Storage accepts crafted output from the end of the hotbar backwards,
// but returns ingredients starting at the first main inventory slot.
// Merge compatible stacks throughout the range before using empty slots.
// Caller holds invMu.
func (sess *Session) storePlayerCraftLocked(stack ItemStack, reverse bool, touched *[]int) ItemStack {
	limit := maxStackOfID(stack.ID)
	for _, merge := range []bool{true, false} {
		for i := slotMainStart; i < slotOffhand; i++ {
			slot := i
			if reverse {
				slot = slotOffhand - 1 - (i - slotMainStart)
			}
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

// A partial move changes the stack count without publishing a preview.
// Emptying the input publishes one, even for a stale click.
func (sess *Session) shiftPlayerIngredientLocked(slot int, touched *[]int) []ItemStack {
	source := sess.inv[slot]
	if source.Empty() {
		return nil
	}
	rest := sess.storePlayerCraftLocked(source, false, touched)
	if rest.Count == source.Count {
		return nil
	}
	sess.inv[slot] = rest
	*touched = append(*touched, slot)
	if !rest.Empty() {
		return nil
	}
	return []ItemStack{sess.refreshPlayerCraftLocked()}
}

// A result shift-click repeats while the same output is available. The
// cursor is independent of the move, even if it already holds an item.
func (s *Server) quickMovePlayerCraft(sess *Session, slot int, prediction *containerClickPrediction, stale bool) {
	var touched []int
	sess.invMu.Lock()
	if slot != slotCraftResult {
		previews := sess.shiftPlayerIngredientLocked(slot, &touched)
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
		rest := sess.storePlayerCraftLocked(out, true, &touched)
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
