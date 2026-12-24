package server

import (
	"bytes"
	"testing"

	"mc-go/internal/world"
)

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
