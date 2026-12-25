package server

import (
	"math"
	"slices"
	"testing"
)

func TestMobExperienceRewards(t *testing.T) {
	for _, tc := range []struct {
		kind                   string
		baby, jockey           bool
		size, wantMin, wantMax int32
	}{
		{"tadpole", false, false, 0, 0, 0}, {"cow", false, false, 0, 1, 3}, {"chicken", false, true, 0, 10, 10},
		{"chicken", true, true, 0, 0, 0}, {"wolf", true, false, 0, 0, 0}, {"squid", true, false, 0, 0, 0},
		{"zombie", true, false, 0, 12, 12}, {"piglin", true, false, 0, 5, 5}, {"zoglin", true, false, 0, 5, 5},
		{"hoglin", true, false, 0, 3, 3}, {"hoglin", false, false, 0, 5, 5},
		{"slime", false, false, 4, 4, 4}, {"magma_cube", false, false, 6, 6, 6},
		{"sulfur_cube", false, false, 4, 1, 2}, {"sulfur_cube", true, false, 1, 0, 0},
		{"ravager", false, false, 0, 20, 20}, {"wither", false, false, 0, 50, 50},
		{"iron_golem", false, false, 0, 0, 0}, {"villager", false, false, 0, 0, 0},
	} {
		e := &Entity{Baby: tc.baby, ChickenJockey: tc.jockey, CubeSize: tc.size}
		for _, hi := range []bool{false, true} {
			want := tc.wantMin
			if hi {
				want = tc.wantMax
			}
			draws := 0
			got := mobDeathExperience(e, tc.kind, func(n int32) int32 {
				draws++
				if n != tc.wantMax-tc.wantMin+1 {
					t.Fatalf("%+v unexpected bound %d", tc, n)
				}
				if hi {
					return n - 1
				}
				return 0
			})
			if got != want || draws > 1 || (draws == 0) != (tc.wantMin == tc.wantMax) {
				t.Errorf("%+v got %d in %d draws want %d", tc, got, draws, want)
			}
		}
	}
}

func TestMobExperienceEquipment(t *testing.T) {
	item := ItemStack{ID: 1, Count: 1}
	e := &Entity{Baby: true, Equips: map[int32]ItemStack{equipMainHand: item, equipOffHand: item, equipHelmet: item, equipBoots: {ID: 1}}, BodyItem: item, SaddleItem: item, DropChances: map[string]float64{"mainhand": 0, "offhand": 1, "head": 2}}
	// Both hands and the body slot contribute. The saddle, preserved
	// helmet and empty boots do not. The juvenile multiplier is applied
	// only to the zombie's base reward.
	draws := 0
	roll := func(n int32) int32 {
		if n != 3 {
			t.Fatalf("bonus bound %d", n)
		}
		draws++
		return 2
	}
	if got := mobDeathExperience(e, "drowned", roll); got != 21 || draws != 3 {
		t.Fatalf("reward %d, %d draws", got, draws)
	}
	delete(e.Equips, equipOffHand)
	if got := mobDeathExperience(e, "drowned", roll); got != 18 || draws != 5 {
		t.Fatalf("after drop %d, %d draws", got, draws)
	}
	for _, kind := range []string{"piglin", "iron_golem", "hoglin", "wolf"} {
		mobDeathExperience(e, kind, func(int32) int32 { t.Fatalf("%s rolled equipment", kind); return 0 })
	}
}

func TestExperienceDenominations(t *testing.T) {
	for n, want := range map[int32][]int32{
		0: nil, 2: {1, 1}, 5: {3, 1, 1}, 10: {7, 3}, 12: {7, 3, 1, 1}, 20: {17, 3}, 50: {37, 7, 3, 3}, 100: {73, 17, 7, 3},
		2477 + 1237 + 617 + 307 + 149: {2477, 1237, 617, 307, 149},
	} {
		var got []int32
		for rem := n; rem > 0; {
			v := orbValueFor(rem)
			if v < 1 || v > rem {
				t.Fatalf("invalid denomination %d for remainder %d", v, rem)
			}
			got = append(got, v)
			rem -= v
		}
		if !slices.Equal(got, want) {
			t.Errorf("%d split into %v, want %v", n, got, want)
		}
	}
}

func TestAwardOrbMerge(t *testing.T) {
	const dim = dimOverworld
	m := NewManager()
	e := m.Spawn(&Entity{Type: mustEntityType("experience_orb"), Dim: dim, OrbValue: 3, OrbCount: 2, ItemAge: 79, OrbHP: 4})
	for _, d := range [][3]float64{{.75, 0, 0}, {-.75, 0, 0}, {0, .5, 0}, {0, -1, 0}, {0, 0, .75}, {0, 0, -.75}} {
		e.X, e.Y, e.Z = d[0], d[1], d[2]
		if m.mergeAwardedOrb(dim, 0, 0, 0, 3, e.ID%40) {
			t.Fatal("merged across boundary", d)
		}
	}
	e.X, e.Y, e.Z = math.Nextafter(.75, 0), math.Nextafter(-1, 0), math.Nextafter(-.75, 0)
	if m.mergeAwardedOrb("minecraft:the_end", 0, 0, 0, 3, e.ID%40) || m.mergeAwardedOrb(dim, 0, 0, 0, 7, e.ID%40) || m.mergeAwardedOrb(dim, 0, 0, 0, 3, (e.ID+1)%40) {
		t.Fatal("wrong dimension, value or bucket accepted")
	}
	if !m.mergeAwardedOrb(dim, 0, 0, 0, 3, e.ID%40) || e.OrbCount != 3 || e.ItemAge != 0 || e.OrbValue != 3 || e.OrbHP != 4 {
		t.Fatalf("merged orb count=%d age=%d value=%d health=%d", e.OrbCount, e.ItemAge, e.OrbValue, e.OrbHP)
	}
	m.Remove(e.ID)
	if m.mergeAwardedOrb(dim, 0, 0, 0, 3, e.ID%40) {
		t.Fatal("merged after removal")
	}
}
