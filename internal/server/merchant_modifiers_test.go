package server

import (
	"slices"
	"testing"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

func TestMerchantModifierPools(t *testing.T) {
	if !slices.Equal(data.TradeableEnchantments, append(slices.Clone(data.InEnchantingTableOrder), "binding_curse", "vanishing_curse", "frost_walker", "mending")) {
		t.Fatal("book trade order changed")
	}
	for _, key := range data.TradeableEnchantments {
		if data.Enchantments[key].MaxLevel < 1 {
			t.Fatalf("unknown enchantment %q", key)
		}
	}
	if len(data.TradeablePotions) != 41 || data.TradeablePotions[0] != "wind_charged" || data.TradeablePotions[40] != "long_slow_falling" {
		t.Fatal("tipped arrow options changed")
	}
}

func TestMerchantGeneratedComponents(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		job                string
		level, seed, next  int32
		item               string
		price              int32
		book, gear, potion string
		rgb                int32
	}{
		{"librarian", 1, 33, 666469, "enchanted_book", 30, "mending:1", "", "", 0},
		{"librarian", 1, 484, 664658, "enchanted_book", 64, "sharpness:5", "", "", 0},
		{"leatherworker", 1, 0, 363234, "leather_chestplate", 7, "", "", "", 14123825},
		{"armorer", 4, 4, 656120, "diamond_leggings", 24, "", "projectile_protection:2,unbreaking:1", "", 0},
		{"fletcher", 5, 4, 837650, "tipped_arrow", 2, "", "", "long_turtle_master", 0},
	} {
		t.Run(tc.item+tc.book, func(t *testing.T) {
			prof, ok := VillagerProfessionID(tc.job)
			if !ok {
				t.Fatal("unknown profession")
			}
			e := &Entity{Type: mustEntityType("villager"), VillagerProfID: prof, VillagerLevel: tc.level}
			s.randomSequences = randomSequenceState{defaults: randomSequenceSeed{salt: tc.seed, omitID: true, omitWorldSeed: true}}
			offers, ok := s.generateMerchantOffers(e, "villager")
			if !ok || len(offers) != 2 {
				t.Fatalf("%s generated %d offers, supported %v", tc.job, len(offers), ok)
			}
			ix := slices.IndexFunc(offers, func(o merchantOffer) bool { return o.sell.ID == world.ItemIDs[tc.item] })
			if ix < 0 {
				t.Fatalf("missing %s", tc.item)
			}
			o := offers[ix]
			if o.buy.Count != tc.price || o.sell.StoredEnch != tc.book || o.sell.Ench != tc.gear || o.sell.Potion != tc.potion || o.sell.DyedColor != tc.rgb {
				t.Errorf("%s costs %d, book %q, gear %q, potion %q, color %d", tc.item, o.buy.Count, o.sell.StoredEnch, o.sell.Ench, o.sell.Potion, o.sell.DyedColor)
			}
			for _, rng := range s.randomSequences.streams {
				if got := rng.NextIntN(1000000); got != tc.next {
					t.Errorf("next draw %d, want %d", got, tc.next)
				}
			}
		})
	}
}
