package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestGossipPriceAndHero(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "ShopPrice", 2.5, 70, 3.5)
	e := &Entity{Type: mustEntityType("villager"), Offers: []merchantOffer{{buy: ItemStack{ID: world.ItemIDs["wheat"], Count: 18}, priceMul: .2, specialPriceDiff: 2}, {buy: ItemStack{ID: world.ItemIDs["paper"], Count: 2}, priceMul: .05}}}
	e.gossips = villagerGossips{
		p.uuid: {majorNegative: 10, minorNegative: 20, minorPositive: 25, majorPositive: 20, tradingGossip: 24},
		{9}:    {majorNegative: 100},
	}
	e.applyReputationPrice(p.uuid)
	if e.Offers[0].specialPriceDiff != -13 || e.Offers[1].specialPriceDiff != -3 {
		t.Fatalf("reputation adjustments %+v", e.Offers)
	}
	p.effects = map[int32]mobEffectInst{effectHeroOfVillage: {expiry: p.effectNow() + 1}}
	e.applyHeroDiscount(p)
	if e.Offers[0].specialPriceDiff != -18 || e.Offers[0].firstPrice() != 1 || e.Offers[1].specialPriceDiff != -4 {
		t.Fatalf("combined adjustments %+v", e.Offers)
	}
	e.Offers[0].specialPriceDiff = 0
	e.gossips[p.uuid] = gossipValues{minorNegative: 7}
	e.applyReputationPrice(p.uuid)
	if e.Offers[0].specialPriceDiff != 2 {
		t.Fatal("negative reputation did not round down")
	}
	e.Offers[0].specialPriceDiff = 0
	e.Offers[0].priceMul = .2
	e.gossips[p.uuid] = gossipValues{minorNegative: 5}
	e.applyReputationPrice(p.uuid)
	if e.Offers[0].specialPriceDiff != 1 {
		t.Fatal("price multiplication lost single precision")
	}
}

func TestVillagerGossipCodec(t *testing.T) {
	var target = [16]byte{0x80, 2, 5, 3, 0xff, 0xff, 0xff, 0xff, 8, 9, 10, 11, 12, 13, 14, 15}
	row := func(k string, n int32) any {
		return map[string]any{"Target": uuidIntArray(target), "Type": k, "Value": n}
	}
	list := nbt.List{Elem: nbt.TagCompound, Items: []any{
		row("minor_negative", 10), row("minor_negative", 9), row("minor_positive", -1), row("major_positive", 0),
		row("trading", 60), row("unknown", 14), map[string]any{"Type": "trading", "Target": []int32{0, 1}, "Value": int32(3)},
	}}
	e := &Entity{}
	loadMerchant(e, "villager", func(key string) any { return map[string]any{"Gossips": list, "LastGossipDecay": int64(1 << 40)}[key] })
	if e.lastGossipDecay != 1<<40 || len(e.gossips) != 1 || e.gossips[target] != (gossipValues{minorNegative: 9, tradingGossip: 60}) {
		t.Fatalf("loaded %v at %d", e.gossips, e.lastGossipDecay)
	}
	e.addGossip(target, tradingGossip, 2)
	e.addGossip([16]byte{9}, tradingGossip, 2)
	save := map[string]any{}
	merchantSavedFields(e, "villager", save)
	fresh := &Entity{}
	loadMerchant(fresh, "villager", func(key string) any { return save[key] })
	if fresh.gossips[target][tradingGossip] != 25 || !reflect.DeepEqual(e.gossips, fresh.gossips) || fresh.lastGossipDecay != e.lastGossipDecay {
		t.Fatalf("reloaded %v", save)
	}
	loadMerchant(fresh, "villager", func(string) any { return nil })
	if len(fresh.gossips) != 0 || fresh.lastGossipDecay != 0 {
		t.Fatal("cleared fields survived reload")
	}
	save = map[string]any{}
	merchantSavedFields(e, "wandering_trader", save)
	if save["Gossips"] != nil || save["LastGossipDecay"] != nil {
		t.Fatal("trader saved villager memories")
	}
}

func TestVillagerReputationClock(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	id := [16]byte{1}
	e := &Entity{Type: mustEntityType("villager"), VillagerLevel: 2}
	e.gossips = villagerGossips{id: {majorNegative: 12, minorNegative: 21, minorPositive: 25, majorPositive: 20, tradingGossip: 3}}
	e.decayGossip(33)
	e.decayGossip(24032)
	if e.gossips[id][minorNegative] != 21 || e.lastGossipDecay != 33 {
		t.Fatal("early daily update")
	}
	e.decayGossip(24033)
	if e.gossips[id] != (gossipValues{majorNegative: 2, minorPositive: 24, majorPositive: 20}) {
		t.Fatalf("daily gossip %v", e.gossips)
	}
	e.decayGossip(120033)
	if e.gossips[id] != (gossipValues{minorPositive: 23, majorPositive: 20}) {
		t.Fatalf("catch-up %v", e.gossips)
	}
	other := [16]byte{2}
	e.NoAI = true
	s.merchantExperience(e, &merchantOffer{}, id)
	s.merchantExperience(e, &merchantOffer{}, other)
	s.villagerTradeTick(e)
	if e.pendingTrade == nil || len(e.gossips) != 1 {
		t.Fatal("NoAI credited a pending trade")
	}
	e.NoAI = false
	s.villagerTradeTick(e)
	s.villagerTradeTick(e)
	if e.pendingTrade != nil || e.gossips[id][tradingGossip] != 0 || e.gossips[other][tradingGossip] != 2 {
		t.Fatalf("batch %v", e.gossips)
	}
	e.decayGossip(144033)
	if _, exists := e.gossips[other]; exists {
		t.Fatal("empty target survived decay")
	}
}
