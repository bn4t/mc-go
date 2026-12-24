package server

import (
	"bytes"
	"testing"

	"mc-go/internal/world"
)

func TestMerchantFeedbackClock(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		kind         string
		idle, active int32
	}{{"villager", 1695, 1700}, {"wandering_trader", 1725, 1733}} {
		e := &Entity{Type: mustEntityType(tc.kind), Silent: true}
		if got := mobAmbientSoundID(e, tc.kind); got != tc.idle {
			t.Errorf("%s idle = %d", tc.kind, got)
		}
		m := &merchantState{sel: merchantOffNone}
		e.trading = m
		if got := mobAmbientSoundID(e, tc.kind); got != tc.active {
			t.Errorf("%s trading = %d", tc.kind, got)
		}
		s.merchantFeedback(e)
		if e.ambientSoundTime != 0 {
			t.Fatal("empty inputs restarted voice timer")
		}
		m.slots[merchantBuyB] = ItemStack{ID: world.ItemIDs["wheat"], Count: 1}
		for _, t0 := range []int32{-80, -61, -60, -59, 0} {
			e.ambientSoundTime = t0
			s.merchantFeedback(e)
			want := t0
			if t0 > -60 {
				want = -80
			}
			if e.ambientSoundTime != want {
				t.Errorf("%s timer after %d = %d, want %d", tc.kind, t0, e.ambientSoundTime, want)
			}
		}
		e.trading = nil
		e.ambientSoundTime = 0
		s.merchantFeedback(e)
		if e.ambientSoundTime != 0 || mobAmbientSoundID(e, tc.kind) != tc.idle {
			t.Error("closed menu left active feedback")
		}
	}
}

func TestWanderingTraderDelay(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("wandering_trader"), Living: true, NoAI: true, Dim: dimOverworld})
	for _, delay := range []int32{-1, 0, 1, 2} {
		e.DespawnDelay = delay
		e.trading = &merchantState{}
		if s.traderDespawn(e) || e.DespawnDelay != delay {
			t.Fatalf("active buyer changed delay %d", delay)
		}
	}
	e.trading = nil
	if s.traderDespawn(e) || e.DespawnDelay != 1 {
		t.Fatal("countdown failed to resume")
	}
	if !s.traderDespawn(e) || e.DespawnDelay != 0 {
		t.Fatal("trader stayed past deadline")
	}
}

func TestMerchantHeroPrices(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "Discount", 2.5, 70, 3.5)
	p.effects = map[int32]mobEffectInst{effectHeroOfVillage: {amplifier: 2, expiry: p.effectNow() + 1}}
	cost := ItemStack{ID: world.ItemIDs["wheat"], Count: 24}
	secondary := ItemStack{ID: world.ItemIDs["emerald"], Count: 7}
	e := &Entity{Type: mustEntityType("villager"), Offers: []merchantOffer{{buy: cost, buyB: secondary, specialPriceDiff: 3, demand: 2, priceMul: .25}, {buy: cost.withCount(1)}}}
	e.applyHeroDiscount(p)
	o := &e.Offers[0]
	if o.specialPriceDiff != -7 || o.firstPrice() != 29 || o.buy != cost || o.buyB != secondary {
		t.Fatalf("discounted demand price %d, special price %d", o.firstPrice(), o.specialPriceDiff)
	}
	if e.Offers[1].specialPriceDiff != -1 || e.Offers[1].firstPrice() != 1 {
		t.Fatal("minimum price or discount changed")
	}
	p.effectFrozenTicks++
	e.applyHeroDiscount(p)
	if o.specialPriceDiff != -7 {
		t.Fatal("expired effect changed the price")
	}
}

func TestMerchantRefusalMetadata(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "Refused", 2.5, 70, 3.5)
	e := &Entity{Type: mustEntityType("villager"), Living: true, Silent: true, NoAI: true, Dim: dimOverworld, VillagerTypeID: 2, VillagerLevel: 1}
	// Flush the initial non-default mob fields before observing the refusal.
	encodeLivingMetadataDirty(e, nil)
	if s.canStartTrade(p, e, 0) || e.Offers == nil || e.unhappyTicks != 40 || !e.MetaDirty {
		t.Fatal("silent refusal did not initialize offers or head shake")
	}
	if body := encodeLivingMetadataDirty(e, nil); !bytes.Equal(body, []byte{18, 1, 40, 255}) {
		t.Fatalf("initial refusal metadata %x", body)
	}
	e.MetaDirty = false
	s.refuseTrade(e)
	if e.MetaDirty {
		t.Fatal("repeat dirtied the same counter")
	}
	e.unhappyTicks = 8
	encodeLivingMetadataDirty(e, nil)
	if body := encodeLivingMetadata(e, nil); !bytes.Contains(body, []byte{18, 1, 8}) {
		t.Fatalf("new observer metadata %x", body)
	}
	s.refuseTrade(e)
	if body := encodeLivingMetadataDirty(e, nil); !bytes.Equal(body, []byte{18, 1, 40, 255}) {
		t.Fatalf("reset metadata %x", body)
	}
}
