package server

// A number key or the offhand key exchanges two menu slots without
// touching the cursor. Only an empty hand can take a crafting result.
func (s *Server) swapPlayerSlot(sess *Session, slot int, button byte, prediction *containerClickPrediction, stale bool) {
	hand, ok := inventorySwapSlot(button)
	if !ok || slot == int(hand) {
		s.syncPlayerPickup(sess, nil, prediction, stale)
		return
	}
	sess.invMu.Lock()
	var touched []int
	var previews, leftovers []ItemStack
	var overflow ItemStack
	old, incoming := sess.inv[slot], sess.inv[hand]
	switch {
	case slot == slotCraftResult && !old.Empty() && incoming.Empty():
		grid := sess.playerCraftGridLocked()
		if grid.hasPlayerInputs() {
			s.cartographyApplyPost(sess, &old)
			sess.inv[hand] = old
			sess.addItemStat(statCrafted, old.ID, old.Count)
			take := sess.consumePlayerRecipeLocked(grid, true)
			touched = append(take.inputs, int(hand))
			previews, leftovers = take.previews, take.leftovers
		}
	case (!old.Empty() && incoming.Empty()) || gestureSlotMayPlace(sess, nil, slot, incoming):
		limit := gestureSlotMax(nil, slot, incoming)
		if incoming.Count > limit {
			// Armor takes one from a stack. Store the displaced item with
			// ordinary pickup priority before deciding which slots changed.
			sess.inv[slot] = incoming.withCount(limit)
			sess.inv[hand].Count -= limit
			var moved []pickupSlotUpdate
			overflow, moved = sess.mergePickupStackLocked(old)
			for _, u := range moved {
				if u.slot != hand {
					touched = append(touched, int(u.slot))
				}
			}
		} else {
			sess.inv[slot], sess.inv[hand] = incoming, old
		}
		if slot >= slotCraftStart && slot < slotArmorStart {
			// Even exchanging identical ingredients publishes one preview.
			previews = append(previews, sess.refreshPlayerCraftLocked())
		}
		if !menuRemoteStackEqual(old, sess.inv[slot]) {
			touched = append(touched, slot)
		}
		if !menuRemoteStackEqual(incoming, sess.inv[hand]) {
			touched = append(touched, int(hand))
		}
	}
	sess.invMu.Unlock()
	if !overflow.Empty() && sess.mode() != GameModeCreative {
		s.throwPlayerStack(sess, overflow)
	}
	s.syncPlayerPickup(sess, touched, prediction, stale, previews...)
	s.placeCraftLeftovers(sess, leftovers)
}
