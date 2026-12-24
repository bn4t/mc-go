package server

import (
	"testing"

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
