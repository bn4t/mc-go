package server

import (
	"slices"
	"testing"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

func TestMerchantPoolInventory(t *testing.T) {
	recipes := data.VillagerTrades()
	if len(data.TradeSets) != 68 || len(recipes) != 388 {
		t.Fatalf("%d pools, %d trades", len(data.TradeSets), len(recipes))
	}
	referenced := map[string]bool{}
	for name, pool := range data.TradeSets {
		expected := 2
		switch name {
		case "wandering_trader/common":
			expected = 5
		case "librarian/level_5":
			expected = 3 // only two candidates are available
		}
		if len(pool.Trades) == 0 || pool.Amount != expected || pool.Sequence != "minecraft:trade_set/"+name {
			t.Errorf("pool %s = %+v", name, pool)
		}
		seen := map[string]bool{}
		for _, id := range pool.Trades {
			entry := recipes[id]
			if seen[id] || entry == nil {
				t.Fatalf("invalid or repeated %s in %s", id, name)
			}
			seen[id], referenced[id] = true, true
			for _, cost := range []string{"wants", "gives", "additional_wants"} {
				if cost == "additional_wants" && entry[cost] == nil {
					continue
				}
				it, ok := merchantItemSpec(entry[cost])
				if !ok || it.ID <= 0 {
					t.Errorf("missing %s in %s: %v", cost, id, entry[cost])
				}
			}
		}
	}
	if len(referenced) != len(recipes) {
		t.Errorf("only %d trades reachable", len(referenced))
	}
	want := []string{"smith/1/coal_emerald", "armorer/1/emerald_iron_leggings", "armorer/1/emerald_iron_boots", "armorer/1/emerald_iron_helmet", "armorer/1/emerald_iron_chestplate"}
	if got := data.TradeSets["armorer/level_1"].Trades; !slices.Equal(got, want) {
		t.Fatalf("nested tag ordering %v", got)
	}
}

func TestMerchantNamedDraws(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	const seq = "minecraft:trade_set/farmer/level_1"
	farmer, _ := VillagerProfessionID("farmer")
	e := &Entity{Type: mustEntityType("villager"), VillagerProfID: farmer, VillagerLevel: 1}
	s.randomSequences = randomSequenceState{defaults: randomSequenceSeed{salt: 17, omitWorldSeed: true, omitID: true}}
	pool := data.TradeSets["farmer/level_1"]
	original := slices.Clone(pool.Trades)
	offers, ok := s.generateMerchantOffers(e, "villager")
	if !ok || len(offers) != 2 || offers[0].buy.ID != world.ItemIDs["wheat"] || offers[1].buy.ID != world.ItemIDs["carrot"] || offers[0].buy.Count != 20 || !offers[0].rewardExp {
		t.Fatal("seed 17 did not select wheat and carrots")
	}
	if !slices.Equal(original, pool.Trades) {
		t.Fatal("drawing mutated shared tag members")
	}
	if len(s.randomSequences.streams) != 1 || s.randomSequences.revision == 0 || s.drawRandomSequence(seq, 1000000) != 169076 {
		t.Fatal("draw count or named sequence changed")
	}
	if s.drawRandomSequence("minecraft:trade_set/farmer/level_2", 1000000) != 14165 {
		t.Fatal("another pool consumed draws")
	}
}

func TestMerchantLazyStock(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "LazyBuyer", 2.5, 70, 3.5)
	farmer, _ := VillagerProfessionID("farmer")
	e := &Entity{Type: mustEntityType("villager"), VillagerProfID: farmer, VillagerLevel: 1, Baby: true}
	if s.canStartTrade(p, e, 1) || e.Offers != nil {
		t.Fatal("baby initialized stock")
	}
	e.Baby = false
	e.Offers = []merchantOffer{}
	if s.canStartTrade(p, e, 1) || len(s.randomSequences.streams) != 0 {
		t.Fatal("explicit empty stock rerolled")
	}
	e.Offers = nil
	if !s.canStartTrade(p, e, 1) || len(e.Offers) != 2 {
		t.Fatal("first adult interaction did not quote stock")
	}
	e.Offers[0].uses = 3
	const seq = "minecraft:trade_set/farmer/level_1"
	before := *s.randomSequence(seq)
	if !s.canStartTrade(p, e, 0) || e.Offers[0].uses != 3 || before.NextLong() != s.randomSequence(seq).NextLong() {
		t.Fatal("reopen changed stock or sequence")
	}
}
