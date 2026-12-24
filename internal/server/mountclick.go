package server

import (
	"slices"
	"strings"

	"mc-go/internal/data"
)

// The same two menu cells appear even on animals with inactive equipment
// slots. They are never general purpose storage.
func mountMayPlace(e *Entity, slot int, it ItemStack) bool {
	kind, _ := EntityTypeName(e.Type)
	item, _ := itemNameOf(it.ID)
	switch slot {
	case 0:
		return item == "saddle" && slices.Contains(data.EntityTypeTags["can_equip_saddle"], kind)
	case 1:
		switch {
		case llamaDecorTypes[kind]:
			return data.HasItemTag("wool_carpets", item)
		case strings.HasSuffix(item, "_horse_armor"):
			return slices.Contains(data.EntityTypeTags["can_wear_horse_armor"], kind)
		case strings.HasSuffix(item, "_nautilus_armor"):
			return slices.Contains(data.EntityTypeTags["can_wear_nautilus_armor"], kind)
		}
		return false
	default:
		return slot >= 2 && e.HasChest && slot-2 < len(e.MountInv)
	}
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
			if button <= 1 && s.pickupMountSlot(sess, w, slot, button) {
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

func (s *Server) pickupMountSlot(sess *Session, w *openWindow, slot int, button byte) bool {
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
