package server

import (
	"math/rand/v2"
	"slices"

	"mc-go/internal/protocol"
)

func bundleMenuGet(sess *Session, w *openWindow, slot int) ItemStack {
	if w == nil {
		return sess.stackAt(int16(slot))
	}
	if w.craft != nil {
		return sess.craftMenuStack(w.craft, slot)
	}
	return sess.menuStack(slot)
}
func bundleMenuPut(sess *Session, w *openWindow, slot int, it ItemStack) {
	if w == nil {
		sess.setStack(int16(slot), it)
	} else if w.craft != nil {
		sess.setCraftMenuStack(w.craft, slot, it)
	} else {
		sess.setMenuStack(slot, it)
	}
}
func bundleMenuSlot(w *openWindow, slot int) bool {
	if w == nil {
		return slot > 0 && slot < slotCount
	}
	return slot >= 0 && slot < w.menuSize() && (w.craft == nil || slot != 0)
}
func (s *Server) selectBundleItem(sess *Session, slot, index int32) {
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	// Selection addresses a menu slot independently of which click
	// gestures that menu supports. In particular merchant windows expose
	// all 36 player slots. A non-bundle must not be written back.
	size := slotCount
	if w != nil {
		size = w.menuSize()
	}
	if slot < 0 || int(slot) >= size {
		return
	}
	// A furnace recalculates cooking time when its input is placed.
	// A selection mutates only the index on the existing stack.
	if w != nil && w.furnace != nil && int(slot) < furnaceSlots {
		w.dim.furnaces.mu.Lock()
		bundleToggle(&w.furnace.slots[slot], index)
		w.dim.furnaces.mu.Unlock()
		return
	}
	it := bundleMenuGet(sess, w, int(slot))
	before := it
	bundleToggle(&it, index)
	if before != it {
		bundleMenuPut(sess, w, int(slot), it)
	}
}

// handleBundleClickPacket applies 26.2's bundle item click overrides before
// ordinary pickup. Typed slots reuse the shared menu filters, capacity,
// take callbacks and result refresh; crafting results retain their recipe path.
func (s *Server) handleBundleClickPacket(sess *Session, p protocol.Packet, stalePlayer bool) bool {
	r := protocol.NewPacketReader(p.Data)
	win, err := r.VarInt()
	if err != nil {
		return false
	}
	state, err := r.VarInt()
	if err != nil {
		return false
	}
	slot, err := r.Short()
	if err != nil {
		return false
	}
	button, err := r.Byte()
	if err != nil {
		return false
	}
	mode, err := r.VarInt()
	if err != nil || mode != 0 || button > 1 {
		return false
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	current := int32(0)
	if w != nil {
		current = w.id
	}
	if win != current || !gestureMenuSupported(w) || !bundleMenuSlot(w, int(slot)) {
		return false
	}
	cur := sess.carriedBuffer()
	target := bundleMenuGet(sess, w, int(slot))
	if !cur.canEditBundle() && !target.canEditBundle() {
		return false
	}
	// A bundle can be on either side of the click. Reconcile the
	// ordinary inventory or chest slot independently of the cursor.
	predict := sess.ver.Protocol == ProtocolVersion &&
		(w == nil && slot >= slotMainStart || w != nil && (w.chest != nil || w.mount != nil))
	if stalePlayer && !predict {
		return false
	}
	decoded, ok := sess.readClickPrediction(r, predict)
	if !ok {
		return true
	}
	var prediction *containerClickPrediction
	if predict {
		prediction = &decoded
	}
	if w == nil {
		if state != sess.invState.Load() {
			_ = s.sendContainerContent(sess)
			return true
		}
	} else if !s.checkClickState(sess, w, state) {
		return true
	}

	handled := false
	sound := ""
	var changes menuGestureChanges
	if cur.canEditBundle() {
		if button == 0 && !target.Empty() {
			handled = true
			probe, source := cur, target
			capacity := bundleInsert(&probe, &source)
			taken := s.gestureTakeSlot(sess, w, int(slot), target.Count, capacity, &changes)
			if bundleInsert(&cur, &taken) > 0 {
				sound = "insert"
			} else {
				sound = "insert_fail"
			}
		}
		if button == 1 && target.Empty() {
			handled = true
			removed := bundleRemove(&cur)
			remainder := removed
			if !removed.Empty() && gestureSlotMayPlace(sess, w, int(slot), removed) {
				count := min(removed.Count, gestureSlotMax(w, int(slot), removed))
				s.gestureSetSlot(sess, w, int(slot), removed.withCount(count), &changes)
				remainder.Count -= count
			}
			if !remainder.Empty() {
				bundleInsert(&cur, &remainder)
			} else if !removed.Empty() {
				sound = "remove_one"
			}
		}
	}
	if !handled && target.canEditBundle() {
		modifiable := gestureSlotMayPickup(sess, w, int(slot)) && gestureSlotMayPlace(sess, w, int(slot), target)
		if button == 0 && !cur.Empty() {
			handled = true
			if modifiable && bundleInsert(&target, &cur) > 0 {
				sound = "insert"
				s.gestureSetSlot(sess, w, int(slot), target, &changes)
			} else {
				sound = "insert_fail"
			}
		}
		if button == 1 && cur.Empty() {
			handled = true
			if modifiable {
				cur = bundleRemove(&target)
				if !cur.Empty() {
					sound = "remove_one"
					s.gestureSetSlot(sess, w, int(slot), target, &changes)
				}
			}
		}
		if !handled {
			before := target
			bundleToggle(&target, -1)
			if target != before {
				bundleMenuPut(sess, w, int(slot), target)
			}
		}
	}
	if !handled {
		return false
	}
	s.setCarriedLocked(sess, cur)
	if w == nil && prediction != nil {
		offhand := slices.Contains(changes.slots, slotOffhand)
		s.syncPlayerPickup(sess, changes.slots, prediction, stalePlayer, sess.stackAt(slotCraftResult))
		if offhand {
			s.broadcastEquipment(sess)
		}
	} else {
		s.gestureSync(sess, w, &changes, prediction)
	}

	if sound != "" {
		if id, ok := SoundEventID("item.bundle." + sound); ok {
			x, y, z, _, _, _ := sess.Pos()
			volume, pitch := float32(0.8), float32(0.8)+float32(s.rng.next()>>40)*(1.0/16777216.0)*0.4
			if sound == "insert_fail" {
				volume, pitch = 1, 1
			}
			body := registeredSoundBody(id, srcPlayers, x, y, z, volume, pitch, int64(rand.Uint64()))
			s.broadcastPositionedSound(sess.dimName(), x, y, z, volume, body, sess)
		}
	}
	return true
}
