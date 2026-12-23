package server

import (
	"slices"

	"mc-go/internal/protocol"
)

// Plain player storage and 2x2 ingredients accept the same pickup
// gestures. Equipment and the take-only result have their own rules.
func (s *Server) handlePlayerPickup776(sess *Session, slot int16, button byte, mode int32, r *protocol.PacketReader, stale bool) bool {
	grid := slot >= slotCraftStart && slot < slotArmorStart
	if mode != 0 || (!grid && (slot < slotMainStart || slot >= slotOffhand)) {
		return false
	}
	prediction, ok := sess.readClickPrediction(r, true)
	if !ok {
		return true
	}
	var touched []int
	previews := 0
	if button <= 1 {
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
				result, _, ok := craftResult(sess.playerCraftGridLocked(), &s.maps)
				if !ok {
					result = ItemStack{}
				}
				sess.inv[slotCraftResult] = result
				previews = 1
				if placed.Empty() {
					previews++
				}
			}
		}
		sess.invMu.Unlock()
	}
	s.syncPlayerPickup(sess, touched, &prediction, stale, previews)
	return true
}

// Crafting previews precede corrections, even when the preview stayed
// empty. A stale revision replaces the corrections with a full snapshot.
func (s *Server) syncPlayerPickup(sess *Session, touched []int, prediction *containerClickPrediction, stale bool, previews int) {
	send := func(slot int16) {
		sess.invState.Store((sess.invState.Load() + 1) & 32767)
		_ = s.sendContainerSlot(sess, slot, sess.stackAt(slot))
	}
	offhand := slices.Contains(touched, slotOffhand)
	for range previews {
		send(slotCraftResult)
	}
	if stale {
		s.resyncClickWindow(sess, nil, sess.invState.Load())
	} else {
		corrections := prediction.correctedSlots(sess, nil, touched)
		slices.Sort(corrections)
		for _, slot := range slices.Compact(corrections) {
			send(int16(slot))
		}
		s.reconcileContainerCursor(sess, &prediction.cursor)
	}
	if offhand {
		s.broadcastEquipment(sess)
	}
}
