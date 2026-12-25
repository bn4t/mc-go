package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestMerchantAdjustedCost(t *testing.T) {
	for _, tc := range []struct {
		item                  string
		base, demand, special int32
		multiplier            float32
		want                  int32
	}{
		{"paper", 4, 2, 3, .5, 11}, {"wheat", 3, 1, -1, .5, 3},
		{"emerald", 2, -3, -2, .15, 1}, {"wheat", 95, 0, 0, 0, 64},
		{"wheat", 95, 0, -100, 0, 1}, {"ender_pearl", 40, 0, 0, 0, 16},
		{"diamond_sword", 2, 0, 0, 0, 1},
	} {
		offer := merchantOffer{buy: ItemStack{ID: world.ItemIDs[tc.item], Count: tc.base}, demand: tc.demand, specialPriceDiff: tc.special, priceMul: tc.multiplier}
		if got := offer.firstPrice(); got != tc.want || offer.buy.Count != tc.base {
			t.Fatalf("%+v price %d, advertised %d", tc, got, offer.buy.Count)
		}
	}
}

func TestMerchantMatchAndPreview(t *testing.T) {
	cost := ItemStack{ID: world.ItemIDs["wheat"], Count: 2}
	second := ItemStack{ID: world.ItemIDs["emerald"], Count: 1}
	e := &Entity{Offers: []merchantOffer{
		{buy: cost, sell: second, maxUses: 4},
		{buy: cost.withCount(3), sell: ItemStack{ID: world.ItemIDs["paper"], Count: 2}, maxUses: 1},
		{buy: cost, buyB: second, sell: ItemStack{ID: world.ItemIDs["book"], Count: 1}, maxUses: 1},
	}}
	for _, tc := range []struct {
		sel         int32
		a, b        ItemStack
		want, first int
	}{
		{0, cost, ItemStack{}, 0, 0},
		{0, ItemStack{}, cost, 0, 1},
		{1, cost, ItemStack{}, -1, 0},
		{1, cost.withCount(3), ItemStack{}, 1, 0},
		{2, second, cost, 2, 1},
		{2, cost, second, 2, 0},
		{2, cost, ItemStack{}, -1, 0},
		{0, second, cost, 2, 1},
		{1, second, cost, -1, 0},
	} {
		m := merchantState{sel: tc.sel, slots: [3]ItemStack{tc.a, tc.b}}
		got, slot := m.matchingOffer(e)
		var want *merchantOffer
		if tc.want >= 0 {
			want = &e.Offers[tc.want]
		}
		if got != want || slot != tc.first {
			t.Fatalf("hint %d payment %d/%d matched %p in %d, want %p in %d", tc.sel, tc.a.Count, tc.b.Count, got, slot, want, tc.first)
		}
	}
	e.Offers[0].uses = e.Offers[0].maxUses
	m := merchantState{slots: [3]ItemStack{cost}}
	if got, _ := m.matchingOffer(e); got != nil {
		t.Fatal("sold-out recipe produced a result")
	}
}

func TestMerchantComponentRequirements(t *testing.T) {
	cost := ItemStack{ID: world.ItemIDs["paper"], Count: 1, Name: "Wanted"}
	item := cost.withCount(5)
	var err error
	item.CustomData, err = newItemCustomData(map[string]any{"x": int32(1), "y": int32(2)})
	if err != nil {
		t.Fatal(err)
	}
	if !merchantAccepts(cost, item) {
		t.Fatal("extra component blocked a match")
	}
	cost.CustomData, err = newItemCustomData(map[string]any{"x": int32(1)})
	if err != nil {
		t.Fatal(err)
	}
	if merchantAccepts(cost, item) {
		t.Fatal("partial custom data matched")
	}
	item.CustomData = cost.CustomData
	if !merchantAccepts(cost, item) {
		t.Fatal("exact custom data rejected")
	}
	item.Name = "Other"
	if merchantAccepts(cost, item) {
		t.Fatal("different name matched")
	}
}

func TestMerchantOwnershipRelease(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	a := placeSession(t, s, "OldBuyer", 2.5, 70, 3.5)
	b := placeSession(t, s, "NewBuyer", 4.5, 70, 3.5)
	wheat := ItemStack{ID: world.ItemIDs["wheat"], Count: 2}
	emerald := ItemStack{ID: world.ItemIDs["emerald"], Count: 3}
	e := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Living: true, Dim: dimOverworld, X: 3.5, Y: 70, Z: 3.5, VillagerLevel: 1, Offers: []merchantOffer{{buy: wheat, sell: emerald, maxUses: 2, specialPriceDiff: 1}}})
	id, ok := CustomStatID("talked_to_villager")
	if !ok {
		t.Fatal("missing conversation statistic")
	}
	talks := func(p *Session) int32 { return p.ensureStats().counts[statKey{statCustom, id}] }
	s.tradeVillager(a, e.ID, 0)
	first := a.window
	if first == nil || first.merchant != e.trading || talks(a) != 1 {
		t.Fatal("first buyer failed to reserve merchant")
	}
	first.merchant.slots[0] = wheat.withCount(4)
	first.merchant.slots[2] = emerald
	s.tradeVillager(a, e.ID, 0)
	s.tradeVillager(b, e.ID, 0)
	if a.window != first || b.window != nil || talks(a) != 1 || talks(b) != 0 {
		t.Fatal("busy trade was replaced or counted")
	}
	// Interrupt the merchant, then let a second buyer open it before
	// the first player's next menu check.
	s.tpMountTeleport(e, 3.51, 70, 3.5, 0, 0, 0)
	if e.trading != nil || e.Offers[0].specialPriceDiff != 0 {
		t.Fatal("teleport retained the reservation or temporary price")
	}
	s.tradeVillager(b, e.ID, 1)
	if b.window == nil || b.window.merchant != e.trading || talks(b) != 0 {
		t.Fatal("offhand buyer did not get the released merchant")
	}
	e.Offers[0].specialPriceDiff = 2
	var sel protocol.Buffer
	sel.VarInt(0)
	s.handleSelectTrade(a, protocol.Packet{ID: IDPlaySelectTradeSB, Data: sel.Bytes()})
	if first.merchant.sel != merchantOffNone {
		t.Fatal("retired window selected an offer")
	}
	s.handleMerchantClick(a, first, merchantResult, 0, 0, nil)
	if e.Offers[0].uses != 0 || !a.carriedBuffer().Empty() {
		t.Fatal("retired window spent the old payment")
	}
	s.validateEntityMenu(a)
	if a.window != nil || a.stackAt(slotHotbarStart) != wheat.withCount(4) || e.trading != b.window.merchant || e.Offers[0].specialPriceDiff != 2 {
		t.Fatal("late refund disturbed the second trade")
	}
	s.removePlayerMenus(b)
	if e.trading != nil || e.Offers[0].specialPriceDiff != 0 {
		t.Fatal("disconnect retained the buyer or price")
	}
	s.tradeVillager(a, e.ID, 0)
	if a.window == nil || a.window.id != 2 || talks(a) != 2 {
		t.Fatal("busy attempt consumed a window ID or blocked reopening")
	}
	a.window.merchant.slots[0] = wheat
	a.quickCraft.active = true
	s.openCraftingTable(a, world.Pos{X: 2, Y: 70, Z: 4})
	if a.window == nil || a.window.craft == nil || e.trading != nil || a.stackAt(slotHotbarStart) != wheat.withCount(6) || a.quickCraft.active {
		t.Fatal("menu replacement lost an input or retained the old reservation")
	}
}

func TestMerchantDragPreview(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "DragTrade", 2.5, 70, 3.5)
	wheat := ItemStack{ID: world.ItemIDs["wheat"], Count: 2}
	emerald := ItemStack{ID: world.ItemIDs["emerald"], Count: 3}
	e := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Living: true, Dim: dimOverworld, X: 3.5, Y: 70, Z: 3.5, Offers: []merchantOffer{{buy: wheat, sell: emerald, maxUses: 2}}})
	m := &merchantState{entID: e.ID, sel: merchantOffNone}
	e.trading = m
	w := &openWindow{id: 1, kind: menuMerchant, dim: p.dimension(), merchant: m}
	p.initializeWindowLocked(w, 0)
	p.windowState = 32766
	p.carried = wheat.withCount(11)
	click := func(slot int16, button byte, mode int32) {
		t.Helper()
		var b protocol.Buffer
		b.VarInt(w.id)
		b.VarInt(p.windowState)
		b.Short(slot)
		b.Byte(button)
		b.VarInt(mode)
		b.VarInt(0)
		b.Bool(false)
		s.routeClickContainer(p, protocol.Packet{ID: IDPlayClickContainerSB, Data: b.Bytes()})
	}
	// Repeated targets and the result itself never dilute a drag.
	click(-999, 0, 5)
	for _, slot := range []int16{0, 2, 3, 3} {
		click(slot, 1, 5)
	}
	if p.carried.Count != 11 || !m.slots[0].Empty() || p.windowState != 32766 {
		t.Fatal("a drag changed the payment before release")
	}
	click(-999, 2, 5)
	if p.windowState != 1 || p.invState.Load() != 0 || p.carried.Count != 1 || p.menuStack(3) != wheat.withCount(5) || m.slots != ([3]ItemStack{wheat.withCount(5), {}, emerald}) {
		t.Fatalf("after split, state %d/%d, storage %d, payments %d/%d, preview %d, carried %d", p.windowState, p.invState.Load(), p.menuStack(3).Count, m.slots[0].Count, m.slots[1].Count, m.slots[2].Count, p.carried.Count)
	}
	// Pickup-all is disabled across the entire menu, including storage.
	click(4, 0, 6)
	if p.carried.Count != 1 || p.menuStack(3).Count != 5 || p.windowState != 1 {
		t.Fatal("merchant collected matching stacks")
	}
	click(-999, 4, 5)
	click(1, 5, 5)
	click(-999, 6, 5)
	if p.windowState != 3 || !p.carried.Empty() || m.slots[1] != wheat.withCount(1) || !m.slots[2].Empty() || e.Offers[0].uses != 0 {
		t.Fatalf("second payment, state %d, carried %d, slots %d/%d/%d", p.windowState, p.carried.Count, m.slots[0].Count, m.slots[1].Count, m.slots[2].Count)
	}
}

func TestMerchantPurchaseRequiresCurrentPaymentAndStock(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "MatchTrade", 2.5, 70, 3.5)
	wheat := ItemStack{ID: world.ItemIDs["wheat"], Count: 2}
	emerald := ItemStack{ID: world.ItemIDs["emerald"], Count: 3}
	m := &merchantState{slots: [3]ItemStack{wheat.withCount(5), {}, emerald}}
	w := &openWindow{id: 1, kind: menuMerchant, merchant: m}
	sess.window = w
	e := &Entity{Type: mustEntityType("villager"), VillagerLevel: 2, Offers: []merchantOffer{{buy: wheat, sell: emerald, maxUses: 1, xp: 7}}}
	id, ok := CustomStatID("traded_with_villager")
	if !ok {
		t.Fatal("trade statistic missing")
	}
	check := func(want bool, n int32) {
		t.Helper()
		u := merchantMove{sess: sess, w: w}
		got := u.purchase(s, e, 0, 0)
		count := sess.ensureStats().counts[statKey{statCustom, id}]
		if got != want || e.Offers[0].uses != n || count != n || e.VillagerXP != 7*n {
			t.Fatalf("purchase %t, uses %d, statistic %d, xp %d, want accepted=%t purchases=%d", got, e.Offers[0].uses, count, e.VillagerXP, want, n)
		}
	}
	// The preview can be stale after a price, stock or item change.
	e.Offers[0].specialPriceDiff = 4
	check(false, 0)
	e.Offers[0].specialPriceDiff = 0
	m.slots[2] = emerald.withCount(4)
	check(false, 0)
	m.slots[2] = emerald
	s.setCarriedLocked(sess, emerald.withCount(62))
	check(false, 0)
	if m.slots[0].Count != 5 || sess.carriedBuffer().Count != 62 {
		t.Fatal("refusal changed the payment or cursor")
	}
	s.setCarriedLocked(sess, emerald.withCount(61))
	check(true, 1)
	if m.slots[0].Count != 3 || !m.slots[2].Empty() || sess.carriedBuffer().Count != 64 {
		t.Fatal("payment, preview or result after exhausting offer")
	}
	s.setCarriedLocked(sess, ItemStack{})
	m.slots[2] = emerald
	check(false, 1)
	if m.slots[0].Count != 3 || !sess.carriedBuffer().Empty() {
		t.Fatal("sold-out offer changed the payment or cursor")
	}
}

func TestMerchantSpectatorSelection(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	buyer := placeSession(t, s, "Viewer", 2.5, 70, 3.5)
	wheat := ItemStack{ID: world.ItemIDs["wheat"], Count: 4}
	result := ItemStack{ID: world.ItemIDs["emerald"], Count: 2}
	e := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Living: true, Dim: dimOverworld, X: 3.5, Y: 70, Z: 3.5, VillagerLevel: 1, Offers: []merchantOffer{{buy: wheat, sell: result, maxUses: 3}}})
	buyer.setStack(slotHotbarStart, wheat)
	s.tradeVillager(buyer, e.ID, 0)
	w := buyer.window
	if w == nil || w.merchant == nil || w.merchant != e.trading {
		t.Fatal("missing merchant")
	}
	buyer.setMode(GameModeSpectator)
	hint := protocol.Packet{ID: IDPlaySelectTradeSB, Data: []byte{0}}
	buyer.setPos(17, 70, 3.5, 0, 0, true)
	s.handleSelectTrade(buyer, hint)
	if !w.merchant.slots[0].Empty() || buyer.stackAt(slotHotbarStart) != wheat || buyer.windowState != 1 {
		t.Fatal("out-of-range hint accepted")
	}
	buyer.setPos(2.5, 70, 3.5, 0, 0, true)
	s.handleSelectTrade(buyer, hint)
	if w.merchant.slots[0] != wheat || w.merchant.slots[2] != result || !buyer.stackAt(slotHotbarStart).Empty() || buyer.windowState != 4 {
		t.Fatal("spectator selection did not move the payment and show the result")
	}
	s.handleContainerClick776(buyer, clickWindowPacket(t, buyer, w.id, 2, 0, 0))
	if w.merchant.slots[0] != wheat || w.merchant.slots[2] != result || !buyer.carriedBuffer().Empty() || e.Offers[0].uses != 0 || buyer.windowState != 5 {
		t.Fatal("spectator click must refresh without buying")
	}
	s.retireMenu(buyer, w)
	if buyer.stackAt(slotHotbarStart) != wheat || !buyer.stackAt(slotHotbarStart+1).Empty() || e.trading != nil {
		t.Fatal("wrong returned payment or merchant owner")
	}
}
