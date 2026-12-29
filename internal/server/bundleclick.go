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
func bundleMenuSlot(w *openWindow, slot int, craftResults bool) bool {
	if w == nil {
		return slot >= 0 && slot < slotCount && (slot != slotCraftResult || craftResults)
	}
	return slot >= 0 && slot < w.menuSize() && (w.craft == nil || slot != craftTableResult || craftResults)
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

// A crafted output is indivisible even if individual ingredients can
// enter a bundle one at a time. Probe capacity before map processing,
// then consume exactly one recipe only after storing the entire output.
func (sess *Session) craftIntoBundle(cur *ItemStack) (playerCraftTake, bool) {
	sess.invMu.Lock()
	defer sess.invMu.Unlock()
	out := sess.inv[slotCraftResult]
	grid := sess.playerCraftGridLocked()
	if out.Empty() || !grid.hasPlayerInputs() {
		return playerCraftTake{}, false
	}
	probe, sample := *cur, out
	if bundleInsert(&probe, &sample) != out.Count {
		return playerCraftTake{}, false
	}
	if out.MapPost != 0 {
		sess.server.cartographyApplyPost(sess, &out)
		probe, sample = *cur, out
		if bundleInsert(&probe, &sample) != out.Count {
			return playerCraftTake{}, false
		}
	}
	*cur = probe
	sess.addItemStat(statCrafted, out.ID, out.Count)
	return sess.consumePlayerRecipeLocked(grid, true), true
}

// handleBundleClickPacket applies 26.2's bundle item click overrides before
// ordinary pickup. Typed slots reuse the shared menu filters, capacity,
// take callbacks and result refresh. A crafting result can enter a bundle
// only when the entire output fits.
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
	modern := sess.ver.Protocol == ProtocolVersion
	table := modern && w != nil && w.craft != nil
	grid := modern && w == nil && slot >= slotCraftResult && slot < slotArmorStart
	if win != current || !gestureMenuSupported(w) || !bundleMenuSlot(w, int(slot), modern) {
		return false
	}
	cur := sess.carriedBuffer()
	target := bundleMenuGet(sess, w, int(slot))
	carryingBundle := cur.canEditBundle()
	if !carryingBundle && !target.canEditBundle() {
		return false
	}
	// A bundle can be on either side of the click. Reconcile the
	// ordinary inventory or chest slot independently of the cursor.
	predict := grid || table || modern && (w == nil && slot >= slotMainStart || w != nil && (w.chest != nil || w.mount != nil))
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
	var changes menuGestureChanges
	if table {
		sess.windowMu.Lock()
		changes.staleTable = state != sess.windowState
		sess.windowMu.Unlock()
	} else if w == nil {
		if state != sess.invState.Load() {
			_ = s.sendContainerContent(sess)
			return true
		}
	} else if !s.checkClickState(sess, w, state) {
		return true
	}

	handled := false
	sound := ""
	var take playerCraftTake
	if carryingBundle {
		if button == 0 && !target.Empty() {
			handled = true
			inserted := false
			if grid && slot == slotCraftResult {
				take, inserted = sess.craftIntoBundle(&cur)
				changes.slots = take.inputs
			} else {
				probe, source := cur, target
				capacity := bundleInsert(&probe, &source)
				taken := s.gestureTakeSlot(sess, w, int(slot), target.Count, capacity, &changes)
				inserted = bundleInsert(&cur, &taken) > 0
			}
			sound = "insert_fail"
			if inserted {
				sound = "insert"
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
		// Updating a bundle's contents edits the stack in place. In the
		// table this generates only the override's final result preview.
		update := func() {
			if table {
				sess.setCraftMenuStack(w.craft, int(slot), target)
				changes.slots = append(changes.slots, int(slot))
			} else {
				s.gestureSetSlot(sess, w, int(slot), target, &changes)
			}
		}
		modifiable := gestureSlotMayPickup(sess, w, int(slot)) && gestureSlotMayPlace(sess, w, int(slot), target)
		if button == 0 && !cur.Empty() {
			handled = true
			if modifiable && bundleInsert(&target, &cur) > 0 {
				sound = "insert"
				update()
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
					update()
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
	if table {
		s.publishTablePreview(sess, w)
	}
	if w == nil && prediction != nil {
		offhand := slices.Contains(changes.slots, slotOffhand)
		if grid && slot >= slotCraftStart && len(changes.slots) > 0 {
			// Taking or placing an ingredient publishes its cell previews.
			// Editing a bundle already in the cell only changes its contents.
			sess.invMu.Lock()
			if carryingBundle {
				take.previews = sess.playerInputPreviewsLocked(int(slot))
			} else {
				sess.refreshPlayerCraftLocked()
			}
			sess.invMu.Unlock()
		}
		// Every handled bundle override asks for one final preview, even
		// on a refused take or when a full stale snapshot will follow.
		previews := append(take.previews, sess.stackAt(slotCraftResult))
		s.syncPlayerPickup(sess, changes.slots, prediction, stalePlayer, previews...)
		s.placeCraftLeftovers(sess, take.leftovers)
		if offhand {
			s.broadcastEquipment(sess)
		}
	} else {
		s.gestureSync(sess, w, &changes, prediction)
	}

	if sound != "" {
		if id, ok := SoundEventID("item.bundle." + sound); ok {
			x, y, z, _, _, _ := sess.Pos()
			volume, pitch := float32(0.8), float32(0.8)+float32(float32(s.rng.next()>>40)*(1.0/16777216.0)*0.4)
			if sound == "insert_fail" {
				volume, pitch = 1, 1
			}
			body := registeredSoundBody(id, srcPlayers, x, y, z, volume, pitch, int64(rand.Uint64()))
			s.broadcastPositionedSound(sess.dimName(), x, y, z, volume, body, sess)
		}
	}
	return true
}
