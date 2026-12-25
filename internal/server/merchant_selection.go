package server

import (
	"math"
	"reflect"

	"mc-go/internal/protocol"
)

// The advertised count stays unchanged. Only payment A is adjusted by
// demand and the special price. Demand multiplies in signed 32 bits
// before conversion to a single-precision price.
func (o *merchantOffer) firstPrice() int32 {
	demand := float32(o.buy.Count*o.demand) * o.priceMul
	extra := max(int32(0), nbtFloatInt(math.Floor(float64(demand))))
	return max(1, min(maxStackOfID(o.buy.ID), o.buy.Count+extra+o.specialPriceDiff))
}

// Additional components on the player's stack are allowed. Each named
// component must match as a whole, including every field of custom data.
func merchantAccepts(cost, it ItemStack) bool {
	if it.Empty() || cost.ID != it.ID {
		return false
	}
	plain := cost
	plain.ID, plain.Count = 0, 0
	if plain == (ItemStack{}) {
		return true
	}
	wanted := itemComponentsNBT(cost)
	actual := itemComponentsNBT(it)
	for key, v := range wanted {
		if !reflect.DeepEqual(v, actual[key]) {
			return false
		}
	}
	return true
}

func (o *merchantOffer) accepts(a, b ItemStack) bool {
	if o.unmodeled != nil || !merchantAccepts(o.buy, a) || a.Count < o.firstPrice() {
		return false
	}
	if o.buyB.Empty() {
		return b.Empty()
	}
	return merchantAccepts(o.buyB, b) && b.Count >= o.buyB.Count
}

// Positive hints select a particular recipe. The initial and zero
// hints search in offer order. A single payment can occupy either
// slot, and two different costs may also be supplied in reverse.
func (m *merchantState) matchingOffer(e *Entity) (offer *merchantOffer, first int) {
	for _, i := range []int{merchantBuyA, merchantBuyB} {
		offers := e.Offers
		if m.sel > 0 && int(m.sel) < len(offers) {
			offers = offers[m.sel : m.sel+1]
		}
		for j := range offers {
			o := &offers[j]
			if o.accepts(m.slots[i], m.slots[1-i]) {
				if o.uses < o.maxUses {
					return o, i
				}
				break
			}
		}
	}
	return nil, 0
}

// A selection can empty a payment, move its previous stack through
// several destinations and fill it again. Only the net changes in the
// 39 visible slots advance the revision.
type merchantMove struct {
	sess   *Session
	w      *openWindow
	before map[int]ItemStack
}

func (u *merchantMove) put(slot int, it ItemStack) {
	if u.before == nil {
		u.before = make(map[int]ItemStack)
	}
	if _, ok := u.before[slot]; !ok {
		u.before[slot] = u.sess.menuStack(slot)
	}
	if it.Empty() {
		it = ItemStack{}
	}
	u.sess.setMenuStack(slot, it)
}

func (u *merchantMove) changed() []int {
	var touched []int
	for slot, old := range u.before {
		if !menuRemoteStackEqual(old, u.sess.menuStack(slot)) {
			touched = append(touched, slot)
		}
	}
	return touched
}

// Merge before taking an empty cell. Returning a payment during a
// selection visits the hotbar backwards first. Closing the menu uses
// a different order and may also merge with the offhand.
func (u *merchantMove) transfer(it ItemStack, first, end int, backward bool) ItemStack {
	for pass := 0; pass < 2 && !it.Empty(); pass++ {
		for offset := 0; offset < end-first; offset++ {
			slot := first + offset
			if backward {
				slot = end - 1 - offset
			}
			current := u.sess.menuStack(slot)
			if pass == 0 && !current.Stackable(it) || pass == 1 && !current.Empty() {
				continue
			}
			n := min(it.Count, maxStackOfID(it.ID)-current.Count)
			if n <= 0 {
				continue
			}
			u.put(slot, it.withCount(current.Count+n))
			it.Count -= n
			if it.Count <= 0 {
				return ItemStack{}
			}
		}
	}
	return it
}

func (u *merchantMove) fill(e *Entity, slot int, cost ItemStack) {
	if cost.Empty() {
		return
	}
	var paid ItemStack
	for i := u.w.containerSize(); i < u.w.menuSize(); i++ {
		stack := u.sess.menuStack(i)
		if !merchantAccepts(cost, stack) || !paid.Empty() && !paid.Stackable(stack) {
			continue
		}
		limit := maxStackOfID(stack.ID)
		n := min(stack.Count, limit-paid.Count)
		if n <= 0 {
			break
		}
		paid = stack.withCount(paid.Count + n)
		u.put(i, stack.withCount(stack.Count-n))
		// Each contributing stack changes the payment independently. The
		// first can be too small even when the final stack covers the cost.
		u.put(slot, paid)
		u.sess.server.merchantFeedback(e)
		if paid.Count >= limit {
			break
		}
	}
}

func (u *merchantMove) selectOffer(e *Entity, o *merchantOffer) {
	for i := merchantBuyA; i <= merchantBuyB; i++ {
		paid := u.sess.menuStack(i)
		if paid.Empty() {
			continue
		}
		rest := u.transfer(paid, u.w.containerSize(), u.w.menuSize(), true)
		u.put(i, rest)
		if !rest.Empty() {
			return
		}
	}
	u.fill(e, merchantBuyA, o.buy)
	u.fill(e, merchantBuyB, o.buyB)
}

func (s *Server) handleSelectTrade(sess *Session, p protocol.Packet) {
	sel, ok := s.readPlayVarIntBody(sess, p, "ServerboundSelectTradePacket", 0)
	if !ok {
		return
	}
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	// Selecting an offer still arranges payments after a mode switch.
	// Taking the result is a separate click with its own spectator check.
	if w == nil || w.merchant == nil || sess.dead || (sess.ver.Protocol != ProtocolVersion && sess.mode() == GameModeSpectator) {
		return
	}
	m := w.merchant
	e := s.merchantForMenu(sess, w)
	if e == nil {
		return
	}
	m.sel = sel
	s.merchantFeedback(e)
	u := merchantMove{sess: sess, w: w}
	if sel >= 0 && int(sel) < len(e.Offers) {
		u.selectOffer(e, &e.Offers[sel])
	}
	u.preview(e)
	s.sendContainerMenuSlots(sess, w, u.changed())
}

func (u *merchantMove) preview(e *Entity) {
	var result ItemStack
	if o, _ := u.w.merchant.matchingOffer(e); o != nil {
		result = o.sell
	}
	u.put(merchantResult, result)
}
