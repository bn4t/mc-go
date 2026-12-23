package server

// A player-menu throw publishes crafting previews before each item
// appears. Slot corrections (or one stale snapshot) follow all throws.
func (s *Server) throwPlayerSlot(sess *Session, slot int, button byte, prediction *containerClickPrediction, stale bool) {
	var touched []int
	sess.invMu.Lock()
	first := sess.inv[slot].ID
	for range maxStack {
		out := sess.inv[slot]
		if !sess.carried.Empty() || out.Empty() || out.ID != first {
			break
		}
		count := out.Count
		if button == 0 {
			count = 1
		}
		var take playerCraftTake
		if slot == slotCraftResult {
			grid := sess.playerCraftGridLocked()
			if !grid.hasPlayerInputs() {
				break
			}
			// Dropping one still yields the whole result, but the
			// crafted statistic counts only the requested amount.
			s.cartographyApplyPost(sess, &out)
			sess.addItemStat(statCrafted, out.ID, count)
			take = sess.consumePlayerRecipeLocked(grid, true)
			touched = append(touched, take.inputs...)
		} else {
			if count == out.Count {
				sess.inv[slot] = ItemStack{}
			} else {
				sess.inv[slot].Count -= count
			}
			out.Count = count
			touched = append(touched, slot)
			if slot >= slotCraftStart && slot < slotArmorStart {
				take.previews = sess.playerInputPreviewsLocked(slot)
			}
		}
		sess.invMu.Unlock()
		for _, preview := range take.previews {
			s.sendPlayerPickupSlot(sess, slotCraftResult, preview)
		}
		s.placeCraftLeftovers(sess, take.leftovers)
		s.throwPlayerStack(sess, out)
		sess.invMu.Lock()
		if slot != slotCraftResult || button != 1 {
			break
		}
	}
	sess.invMu.Unlock()
	s.syncPlayerPickup(sess, touched, prediction, stale)
}
