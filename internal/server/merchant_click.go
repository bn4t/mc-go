package server

import "math/rand"

// Recheck the offer at take time, including a reversed pair. A preview
// can outlive a price or stock change. Charge the buyer only after a
// successful transfer to the cursor, inventory or world.
func (u *merchantMove) purchase(s *Server, e *Entity, button byte, mode int32) bool {
	m, sess := u.w.merchant, u.sess
	o, first := m.matchingOffer(e)
	result := m.slots[merchantResult]
	if o == nil || result.Empty() || !menuRemoteStackEqual(result, o.sell) {
		return false
	}
	switch mode {
	case 0:
		cur := sess.carriedBuffer()
		if !cur.Empty() && (!cur.Stackable(result) || cur.Count+result.Count > maxStackOfID(result.ID)) {
			return false
		}
		s.setCarriedLocked(sess, result.withCount(cur.Count+result.Count))
	case 1:
		rest := u.transfer(result, u.w.containerSize(), u.w.menuSize(), true)
		if rest.Count == result.Count {
			return false
		}
	case 2:
		slot, ok := inventorySwapSlot(button)
		if !ok || !sess.stackAt(slot).Empty() {
			return false
		}
		if index := menuSlotForInventory(u.w, slot); index >= 0 {
			u.put(index, result)
		} else {
			sess.setStack(slot, result)
		}
	case 4:
		if !sess.carriedBuffer().Empty() {
			return false
		}
		s.throwPlayerStack(sess, result)
	default:
		return false
	}
	// Taking the result checks the still-valid payment before consuming it.
	s.merchantFeedback(e)
	name, _ := EntityTypeName(e.Type)
	e.ambientSoundTime = -mobAmbient[name].interval
	costs := [2]int32{o.firstPrice(), o.buyB.Count}
	for i, n := range costs {
		if n > 0 {
			slot := first ^ i
			payment := m.slots[slot]
			u.put(slot, payment.withCount(payment.Count-n))
		}
	}
	o.uses++
	sess.addCustomStat("traded_with_villager", 1)
	s.merchantExperience(e, o, sess.uuid)
	s.fireVillagerTrade(sess, e, result)
	u.preview(e)
	return true
}

func (s *Server) merchantExperience(e *Entity, o *merchantOffer, buyer [16]byte) {
	reward := int32(3 + rand.Intn(4))
	if name, _ := EntityTypeName(e.Type); name == "villager" {
		e.VillagerXP += o.xp
		e.pendingTrade = &buyer
		thresholds := [...]int32{0, 10, 70, 150, 250}
		if e.VillagerLevel > 0 && e.VillagerLevel < int32(len(thresholds)) && e.VillagerXP >= thresholds[e.VillagerLevel] {
			e.promotionTicks = 40
			reward += 5
		}
	}
	if o.rewardExp {
		s.spawnXPOrb(e.Dim, e.X, e.Y+.5, e.Z, reward)
	}
}

// Shift-clicking an input withdraws it into the main rows first. The
// player's own rows exchange with the hotbar, without choosing a recipe.
func (u *merchantMove) quickMove(slot int) {
	start, end := u.w.containerSize(), u.w.menuSize()
	switch {
	case slot < start:
	case slot < start+27:
		start += 27
	default:
		end = start + 27
	}
	it := u.sess.menuStack(slot)
	if it.Empty() {
		return
	}
	u.put(slot, u.transfer(it, start, end, false))
}

func (s *Server) handleMerchantClick(sess *Session, w *openWindow, slot int, button byte, mode int32, prediction *containerClickPrediction) {
	if sess.dead || sess.mode() == GameModeSpectator {
		return
	}
	e := s.merchantForMenu(sess, w)
	if e == nil {
		return
	}
	u := merchantMove{sess: sess, w: w}
	var touched []int
	switch {
	case slot == menuOutsideSlot:
		if mode == 0 && button <= 1 {
			s.dropCarriedStack(sess, button)
		}
	case slot < 0 || slot >= w.menuSize():
		return
	case mode == 3:
		if out, ok := creativeClone(sess, sess.carriedBuffer(), sess.menuStack(slot), button); ok {
			s.setCarriedLocked(sess, out)
		}
	case slot == merchantResult:
		if mode == 2 || button <= 1 {
			repeat := mode == 1 || mode == 4 && button == 1
			initial := sess.menuStack(slot)
			for u.purchase(s, e, button, mode) {
				next := sess.menuStack(slot)
				if !repeat || next.Empty() || next.ID != initial.ID {
					break
				}
			}
		}
	default:
		before := sess.menuStack(slot)
		switch mode {
		case 0:
			if button <= 1 && s.pickupMenuSlot(sess, w, slot, button) {
				touched = append(touched, slot)
			}
		case 1:
			if button <= 1 {
				u.quickMove(slot)
			}
		case 2:
			touched = s.typedMenuSwap(sess, w, slot, button)
		case 4:
			it := sess.menuStack(slot)
			if button <= 1 && !it.Empty() && sess.carriedBuffer().Empty() {
				n := it.Count
				if button == 0 {
					n = 1
				}
				u.put(slot, it.withCount(it.Count-n))
				s.throwPlayerStack(sess, it.withCount(n))
			}
		}
		if slot < merchantResult {
			// A normal pickup checks the slot even when both cursor and
			// slot are empty. Other gestures need an actual input change.
			if (mode == 0 && button <= 1) || before != sess.menuStack(slot) {
				s.merchantFeedback(e)
			}
			u.preview(e)
		}
	}
	s.reconcileContainerClick(sess, w, append(touched, u.changed()...), prediction)
}
