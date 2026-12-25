package server

import (
	"maps"
	"testing"
)

func TestMobDropChanceOverride(t *testing.T) {
	e := &Entity{Type: mustEntityType("pillager"), Living: true, PatrolLeader: true}
	empty := func() {
		t.Helper()
		if m := entitySaveMap(e, 0, nil).m["drop_chances"]; m != nil || mobDropChance(e, "head") != float64(float32(.085)) {
			t.Fatalf("unwanted leader override %v", m)
		}
	}
	empty()
	equipPatrolBanner(e)
	if !e.Equips[equipHelmet].Ominous || mobDropChance(e, "head") != 2 || !maps.Equal(savedDropChances(e), map[string]any{"head": float32(2)}) {
		t.Fatalf("no captain guarantee %v", e.DropChances)
	}
	loadMobDropChances(e, map[string]any{"head": .085, "body": -1.0, "feet": "1", "wrong": int32(2)})
	empty()
	loadMobDropChances(e, map[string]any{"head": .3, "feet": int8(0), "body": 1.000000001, "legs": int64(257)})
	if want := map[string]any{"head": float32(.3), "feet": float32(0), "body": float32(1), "legs": float32(257)}; !maps.Equal(savedDropChances(e), want) || mobDropChance(e, "body") != 1 {
		t.Fatalf("bad narrowing %v", e.DropChances)
	}
	loadMobDropChances(e, nil)
	empty()
}

func TestMobDropChanceReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"pig", "1", "2", "1", `{NoAI:1b,NoGravity:1b,drop_chances:{feet:2.0f},Passengers:[{id:"minecraft:pig",NoAI:1b,drop_chances:{mainhand:0.0f,body:1.5d}}]}`})
	check := func(s *Server) {
		t.Helper()
		n := 0
		for _, m := range s.entities.All() {
			if m.Type != mustEntityType("pig") {
				continue
			}
			n++
			want := map[string]float64{"feet": 2}
			if m.Riding != 0 {
				want = map[string]float64{"mainhand": 0, "body": 1.5}
			}
			if !maps.Equal(m.DropChances, want) || m.ExtraNBT["drop_chances"] != nil {
				t.Fatalf("riding %d overrides %v, extras %v", m.Riding, m.DropChances, m.ExtraNBT)
			}
		}
		if n != 2 {
			t.Fatalf("found %d pigs", n)
		}
	}
	check(s)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	if err := cold.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	check(cold)
}
