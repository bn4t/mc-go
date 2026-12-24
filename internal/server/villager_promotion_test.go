package server

import (
	"mc-go/internal/world"
	"reflect"
	"testing"
)

func TestVillagerPromotionClock(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	prof, _ := VillagerProfessionID("farmer")
	e := &Entity{Type: mustEntityType("villager"), Dim: dimOverworld, VillagerProfID: prof, VillagerLevel: 1, VillagerXP: 8, VillagerFinalized: true}
	e.Offers = []merchantOffer{{buy: ItemStack{ID: world.ItemIDs["wheat"], Count: 18}, sell: ItemStack{ID: world.ItemIDs["emerald"], Count: 3}, uses: 1, maxUses: 8, xp: 2}}
	old := e.Offers[0]
	s.randomSequences.defaults = randomSequenceSeed{salt: 12345, omitWorldSeed: true, omitID: true}
	buyer := [16]byte{4}
	s.merchantExperience(e, &old, buyer)
	tick := func(n int) {
		for range n {
			s.villagerTradeTick(e)
		}
	}
	e.trading = &merchantState{}
	tick(41)
	if e.promotionTicks != 40 || e.VillagerLevel != 1 || e.VillagerXP != 10 || e.gossips[buyer][tradingGossip] != 2 {
		t.Fatal("trade credit or pause while trading")
	}
	e.trading = nil
	tick(19)
	e.NoAI = true
	tick(80)
	e.NoAI = false
	tick(20)
	if e.promotionTicks != 1 || e.VillagerLevel != 1 || len(s.randomSequences.streams) != 0 {
		t.Fatal("premature promotion or draw")
	}
	save := map[string]any{}
	merchantSavedFields(e, "villager", save)
	fresh := &Entity{}
	loadMerchant(fresh, "villager", func(key string) any { return save[key] })
	if fresh.promotionTicks != 0 || fresh.VillagerLevel != 1 || fresh.VillagerXP != 10 {
		t.Fatal("transient timer inferred on load")
	}
	tick(1)
	regen, _ := MobEffectID("regeneration")
	if e.VillagerLevel != 2 || e.promotionTicks != 0 || len(e.Offers) != 3 || !reflect.DeepEqual(e.Offers[0], old) || e.Offers[1].buy.ID != world.ItemIDs["pumpkin"] || e.Offers[2].sell.ID != world.ItemIDs["apple"] || e.Effects[regen].expiry != s.clock.count+200 || !e.MetaDirty {
		t.Fatal("promotion did not preserve stock and append level two with regeneration")
	}
	tick(100)
	if e.VillagerLevel != 2 || len(e.Offers) != 3 || s.drawRandomSequence("minecraft:trade_set/farmer/level_2", 1000000) != 877093 {
		t.Fatal("promotion repeated")
	}
}

func TestVillagerPromotionThresholds(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		level, before int32
		promote       bool
	}{
		{1, 7, false}, {1, 8, true}, {2, 67, false}, {2, 68, true}, {3, 147, false}, {3, 148, true}, {4, 247, false}, {4, 248, true}, {5, 299, false},
	} {
		e := &Entity{Type: mustEntityType("villager"), VillagerLevel: tc.level, VillagerXP: tc.before}
		s.merchantExperience(e, &merchantOffer{xp: 2}, [16]byte{})
		if (e.promotionTicks != 0) != tc.promote {
			t.Errorf("level %d, resulting XP %d, timer %d", tc.level, e.VillagerXP, e.promotionTicks)
		}
	}
}
