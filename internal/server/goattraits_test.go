package server

import (
	"math"
	"testing"
)

func TestGoatSpawnTraits(t *testing.T) {
	lowS, lowH := math.Nextafter(0.02, 0), math.Nextafter32(0.1, 0)
	for _, tc := range []struct {
		baby   bool
		scream float64
		horn   float32
		left   bool
		want   goatTraits
	}{
		{false, .02, .1, false, goatTraits{}},
		{false, lowS, .1, true, goatTraits{Screaming: true}},
		{false, .02, lowH, false, goatTraits{MissingRight: true}},
		{false, lowS, lowH, true, goatTraits{Screaming: true, MissingLeft: true}},
		{true, 0, 0, false, goatTraits{Screaming: true}},
		{true, .02, lowH, true, goatTraits{}},
	} {
		if got := goatSpawnTraits(tc.baby, tc.scream, tc.horn, tc.left); got != tc.want {
			t.Fatalf("%+v got %+v", tc, got)
		}
	}
}

func TestGoatTraitsNativeSave(t *testing.T) {
	s := simulationTestServer(t)
	goat, ok := s.summonMobRaw(s.dims[dimOverworld], "goat", 0, -60, 0, false, false)
	if !ok {
		t.Fatal("goat constructor")
	}
	for _, tc := range []struct {
		a, b, c any
		flags   [3]int8
	}{
		{nil, nil, nil, [3]int8{0, 1, 1}},
		{int8(-1), int32(256), int64(-256), [3]int8{1, 0, 0}},
		{-0.01, float32(0.99), -256.1, [3]int8{1, 0, 1}},
		{"true", "false", map[string]any{}, [3]int8{0, 1, 1}},
		{int32(0), int32(1), int32(0), [3]int8{0, 1, 0}},
		{nil, nil, nil, [3]int8{0, 1, 1}},
	} {
		keys := [3]string{"IsScreamingGoat", "HasLeftHorn", "HasRightHorn"}
		record := map[string]any{}
		for i, v := range []any{tc.a, tc.b, tc.c} {
			if v != nil {
				record[keys[i]] = v
			}
		}
		s.applyEntitySave(goat, record)
		saved := entitySaveMap(goat, s.clock.count, s.entities).m
		for i, key := range keys {
			if saved[key] != tc.flags[i] || goat.ExtraNBT[key] != nil {
				t.Fatalf("%v: %s saved %#v, extra %#v, want %d", record, key, saved[key], goat.ExtraNBT[key], tc.flags[i])
			}
		}
		v := mobVoiceOf(goat)
		sound := [3]int32{mobAmbientSoundID(goat, "goat"), v.hurt, v.death}
		want := [3]int32{735, 738, 736}
		if tc.flags[0] == 1 {
			want = [3]int32{744, 747, 745}
		}
		if sound != want {
			t.Fatalf("sounds for %v: got %v, want %v", record, sound, want)
		}
	}
}
