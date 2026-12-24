package server

import (
	"slices"
	"testing"
)

func TestAnimalLoveNativeContinuity(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ticks int32
		cause []int32
	}{
		{"positive", 600, []int32{1, -2, 3, -4}},
		{"expired", 0, []int32{-1, 123, 0, -555}},
		{"zero_uuid", 1, []int32{0, 0, 0, 0}},
		{"unknown", 16777217, nil},
		{"negative", -9, []int32{1, -1, 1, -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := nativeSaveTestServer(t)
			e, ok := source.summonMobRawSpawn(source.dims[dimOverworld], "cow", .5, 0, .5, true, false)
			if !ok {
				t.Fatal("summon failed")
			}
			e.InLove = tc.ticks
			if tc.cause != nil {
				e.loveCause = uuidFromInts(tc.cause)
				e.hasLoveCause = true
			}
			id := e.UUID
			check := func(s *Server, body *Entity, want int32) {
				t.Helper()
				row := entitySaveMap(body, s.clock.count, s.entities).m
				cause, present := row["LoveCause"]
				words, valid := cause.([]int32)
				if row["InLove"] != want || present != (tc.cause != nil) || present && !valid || !slices.Equal(words, tc.cause) {
					t.Fatalf("InLove=%#v LoveCause=%#v, want %d and %#v", row["InLove"], cause, want, tc.cause)
				}
			}
			check(source, e, tc.ticks)
			if err := source.SaveWorld(); err != nil {
				t.Fatal(err)
			}
			restore := func() (*Server, *Entity) {
				t.Helper()
				s := nativeSaveTestServer(t)
				s.WorldDir = source.WorldDir
				if err := s.LoadWorld(); err != nil {
					t.Fatal(err)
				}
				return s, tagBodyByUUID(t, s, id)
			}
			cold, body := restore()
			check(cold, body, tc.ticks)
			mobAgeFrame(body, "cow")
			want := tc.ticks
			if want > 0 {
				want--
			}
			check(cold, body, want)
			if err := cold.SaveWorld(); err != nil {
				t.Fatal(err)
			}
			again, reread := restore()
			check(again, reread, want)
		})
	}
}

func TestAnimalLoveFeedAndDamage(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	player := placeSession(t, s, "Feeder", .5, -60, .5)
	// A session may carry a profile UUID different from its offline name.
	id := [16]byte{0x83, 4, 9, 0, 1, 2, 3, 4, 0xff, 0, 0, 0, 0, 0, 0, 1}
	player.setIdentity("Feeder", id)
	e, ok := s.summonMobRawSpawn(s.dims[dimOverworld], "cow", 1.5, -60, .5, false, false)
	if !ok {
		t.Fatal("summon failed")
	}
	s.beginAnimalLove(e, player)
	if e.InLove != 600 || !e.hasLoveCause || e.loveCause != id || s.loveFeeder(e) != player {
		t.Fatal("lost feeder identity")
	}
	s.entities.Damage(e.ID, 1, "generic", 0)
	if e.InLove != 0 || s.loveFeeder(e) != player {
		t.Fatal("damage must reset the timer and retain the feeder")
	}
	s.beginAnimalLove(e, player)
	if res := s.entities.Damage(e.ID, 1, "generic", 0); !res.Graced || e.InLove != 600 {
		t.Fatal("graced hit changed the timer")
	}
	s.applyEntitySave(e, map[string]any{"LoveCause": []int32{1, 2, 3}, "InLove": "invalid"})
	if e.InLove != 0 || e.hasLoveCause || s.loveFeeder(e) != nil {
		t.Fatal("invalid saved values inherited previous state")
	}
}
