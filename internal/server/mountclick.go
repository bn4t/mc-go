package server

// Equipment cells exist even on mounts with no default item for that
// slot. Check the effective component, including its entity filter.
func mountMayPlace(e *Entity, slot int, it ItemStack) bool {
	if slot >= 2 {
		return e.HasChest && slot-2 < len(e.MountInv)
	}
	kind, _ := EntityTypeName(e.Type)
	// Only some species restrict their equipment slots to tame adults.
	// A rider can request the inventory of a young mount.
	switch kind {
	case "nautilus", "zombie_nautilus":
		if !mountCanOpen(e, false) {
			return false
		}
	case "donkey", "mule", "camel", "camel_husk":
		if slot == 0 && !mountCanOpen(e, false) {
			return false
		}
	}
	switch slot {
	case 0:
		return e.acceptsEquipment("saddle", it)
	case 1:
		return e.acceptsEquipment("body", it)
	}
	return false
}

// Reconcile against the state the client predicted. A stale revision still
// performs the click, then publishes one complete menu including the cursor.
func (s *Server) handleMountClick(sess *Session, w *openWindow, state int32, slot int, button byte, mode int32, prediction *containerClickPrediction) {
	if sess.dead || sess.mode() == GameModeSpectator || w.mount.Dying || w.mountSlots != 2+len(w.mount.MountInv) {
		return
	}
	if slot != menuOutsideSlot && (slot < 0 || slot >= w.menuSize()) {
		return
	}
	sess.windowMu.Lock()
	stale := sess.windowState != state
	sess.windowMu.Unlock()
	var touched []int
	if slot == menuOutsideSlot {
		if mode == 0 && button <= 1 {
			s.dropCarriedStack(sess, button)
		}
	} else {
		switch mode {
		case 0:
			if button <= 1 && s.pickupMenuSlot(sess, w, slot, button) {
				touched = []int{slot}
			}
		case 1:
			if button <= 1 {
				touched = quickMoveMountSlot(sess, w, slot)
			}
		case 2:
			touched = s.typedMenuSwap(sess, w, slot, button)
		case 3:
			if out, ok := creativeClone(sess, sess.carriedBuffer(), sess.menuStack(slot), button); ok {
				s.setCarriedLocked(sess, out)
			}
		case 4:
			if button <= 1 && sess.carriedBuffer().Empty() {
				it := sess.menuStack(slot)
				if !it.Empty() {
					drop := it
					if button == 0 {
						drop = it.withCount(1)
					}
					sess.setMenuStack(slot, mountRemainder(it, drop.Count))
					s.throwPlayerStack(sess, drop)
					touched = []int{slot}
				}
			}
		}
	}
	if stale {
		sess.windowMu.Lock()
		sess.windowState = (sess.windowState + 1) & 32767
		sess.windowMu.Unlock()
		s.sendChestContent(sess)
		return
	}
	s.reconcileContainerClick(sess, w, touched, prediction)
}

func mountRemainder(it ItemStack, used int32) ItemStack {
	if used >= it.Count {
		return ItemStack{}
	}
	return it.withCount(it.Count - used)
}

func (s *Server) pickupMenuSlot(sess *Session, w *openWindow, slot int, button byte) bool {
	cur, target := sess.carriedBuffer(), sess.menuStack(slot)
	old := target
	switch {
	case cur.Empty():
		if target.Empty() {
			return false
		}
		n := target.Count
		if button == 1 {
			n = (n + 1) / 2
		}
		cur, target = target.withCount(n), mountRemainder(target, n)
	case !gestureSlotMayPlace(sess, w, slot, cur):
		return false
	case target.Empty() || target.Stackable(cur):
		n := min(cur.Count, gestureSlotMax(w, slot, cur)-target.Count)
		if n <= 0 {
			return false
		}
		if button == 1 {
			n = 1
		}
		target = cur.withCount(target.Count + n)
		cur = mountRemainder(cur, n)
	case cur.Count <= gestureSlotMax(w, slot, cur):
		cur, target = target, cur
	default:
		return false
	}
	sess.setMenuStack(slot, target)
	s.setCarriedLocked(sess, cur)
	return !menuRemoteStackEqual(old, target)
}

// Move matching stacks before using empty cells. Mount withdrawals scan
// the player inventory backwards, ending at the first main inventory slot.
func quickMoveMountSlot(sess *Session, w *openWindow, slot int) []int {
	moving := sess.menuStack(slot)
	if moving.Empty() {
		return nil
	}
	var touched []int
	transfer := func(first, end int, reverse bool) {
		for pass := 0; pass < 2 && !moving.Empty(); pass++ {
			for index := first; index < end && !moving.Empty(); index++ {
				i := index
				if reverse {
					i = first + end - 1 - index
				}
				other := sess.menuStack(i)
				if (pass == 0 && !other.Stackable(moving)) || (pass == 1 && !other.Empty()) || !gestureSlotMayPlace(sess, w, i, moving) {
					continue
				}
				n := min(moving.Count, gestureSlotMax(w, i, moving)-other.Count)
				if n <= 0 {
					continue
				}
				sess.setMenuStack(i, moving.withCount(other.Count+n))
				moving = mountRemainder(moving, n)
				touched = append(touched, i)
			}
		}
	}
	player := w.containerSize()
	if slot < player {
		transfer(player, w.menuSize(), true)
	} else {
		// Equip one item, then try the rest as cargo. With no space left,
		// a hotbar click moves to the main rows and vice versa.
		transfer(0, 2, false)
		transfer(2, player, false)
		if !moving.Empty() {
			if slot < player+27 {
				transfer(player+27, w.menuSize(), false)
			} else {
				transfer(player, player+27, false)
			}
		}
	}
	if len(touched) == 0 {
		return nil
	}
	sess.setMenuStack(slot, moving)
	return append(touched, slot)
}
