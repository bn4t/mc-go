package server

import (
	"slices"

	"mc-go/internal/protocol"
)

// Plain player storage and 2x2 ingredients accept the same pickup
// gestures. Equipment and the take-only result have their own rules.
func (s *Server) handlePlayerPickup776(sess *Session, slot int16, button byte, mode int32, r *protocol.PacketReader, stale bool) bool {
	grid := slot >= slotCraftStart && slot < slotArmorStart
	storage := slot >= slotMainStart && slot < slotOffhand
	crafting := grid || slot == slotCraftResult
	pickup := mode == 0 && (crafting || storage)
	quick := mode == 1 && crafting
	if !pickup && !quick {
		return false
	}
	prediction, ok := sess.readClickPrediction(r, true)
	if !ok {
		return true
	}
	var touched []int
	var previews []ItemStack
	if button > 1 {
		// Invalid buttons can still carry predictions to correct.
		s.syncPlayerPickup(sess, nil, &prediction, stale)
		return true
	}
	if quick {
		s.quickMovePlayerCraft(sess, int(slot), &prediction, stale)
		return true
	}
	if slot == slotCraftResult {
		take, _ := sess.takeCraftResult(true)
		s.syncPlayerPickup(sess, take.inputs, &prediction, stale, take.previews...)
		s.placeCraftLeftovers(sess, take.leftovers)
		return true
	}

	sess.invMu.Lock()
	cur, old := sess.carried, sess.inv[slot]
	// A right click also swaps unlike stacks. Only splits and deposits
	// onto empty or compatible stacks use the one-item placement path.
	var plain containerSpec
	var placed ItemStack
	if button == 1 && (cur.Empty() || old.Empty() || old.Stackable(cur)) {
		sess.carried, placed = clickRight(cur, old, &plain, int(slot))
	} else {
		sess.carried, placed = clickLeft(cur, old, &plain, int(slot))
	}
	sess.inv[slot] = placed
	if !menuRemoteStackEqual(old, placed) {
		touched = []int{int(slot)}
		if grid {
			result := sess.refreshPlayerCraftLocked()
			previews = append(previews, result)
			if placed.Empty() {
				previews = append(previews, result)
			}
		}
	}
	sess.invMu.Unlock()
	s.syncPlayerPickup(sess, touched, &prediction, stale, previews...)
	return true
}

// Crafting previews precede corrections, even when the preview stayed
// empty. A stale revision replaces the corrections with a full snapshot.
func (s *Server) syncPlayerPickup(sess *Session, touched []int, prediction *containerClickPrediction, stale bool, previews ...ItemStack) {
	offhand := slices.Contains(touched, slotOffhand)
	for _, preview := range previews {
		s.sendPlayerPickupSlot(sess, slotCraftResult, preview)
	}
	if stale {
		s.resyncClickWindow(sess, nil, sess.invState.Load())
	} else {
		corrections := prediction.correctedSlots(sess, nil, touched)
		slices.Sort(corrections)
		for _, slot := range slices.Compact(corrections) {
			s.sendPlayerPickupSlot(sess, int16(slot), sess.stackAt(int16(slot)))
		}
		s.reconcileContainerCursor(sess, &prediction.cursor)
	}
	if offhand {
		s.broadcastEquipment(sess)
	}
}

func (s *Server) sendPlayerPickupSlot(sess *Session, slot int16, stack ItemStack) {
	sess.invState.Store((sess.invState.Load() + 1) & 32767)
	_ = s.sendContainerSlot(sess, slot, stack)
}
