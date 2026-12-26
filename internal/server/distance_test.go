package server

import (
	"math"
	"testing"
)

func TestAdvertisedAndEffectiveDistances(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.ViewDistance, s.SimulationDistance = 8, 6
	if s.advertisedViewDistance() != 8 || s.advertisedSimulationDistance() != 6 {
		t.Fatal("missing startup distances")
	}
	for _, tc := range []struct{ setting, view int }{
		{1, 2}, {0, 2}, {-1, 2}, {math.MinInt32, 2}, {math.MaxInt32, 32}, {128, 32}, {12, 12}, {2, 2},
	} {
		s.SetViewDistance(tc.setting)
		s.SetSimulationDistance(tc.setting)
		if got := s.advertisedViewDistance(); got != int32(tc.setting) {
			t.Fatalf("advertised view %d, want %d", got, tc.setting)
		}
		if got := s.advertisedSimulationDistance(); got != int32(tc.setting) {
			t.Fatalf("advertised simulation %d, want %d", got, tc.setting)
		}
		if got := s.currentViewDistance(); got != tc.view {
			t.Fatalf("view %d yielded radius %d, want %d", tc.setting, got, tc.view)
		}
	}
	if s.ViewDistance != 8 || s.SimulationDistance != 6 {
		t.Fatal("live settings overwrote startup distances")
	}
}

func TestEntityViewCap(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.ViewDistance = 10
	sess := &Session{server: s}
	if got := sess.viewBlocks(); got != 32 {
		t.Fatalf("before Client Information: cap %g, want 32", got)
	}
	for _, tc := range []struct {
		server int
		client byte
		blocks float64
	}{
		{32, 0, 32}, {3, 1, 32}, {3, 2, 32}, {3, 3, 48},
		{3, 127, 48}, {6, 127, 96}, {0, 127, 32}, {100, 127, 512},
	} {
		s.SetViewDistance(tc.server)
		sess.info.ViewDistance = tc.client
		if got := sess.viewBlocks(); got != tc.blocks {
			t.Errorf("server %d, client %d: cap %g, want %g", tc.server, tc.client, got, tc.blocks)
		}
	}
}

func TestDistancePropertyRange(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{
		{"-2147483648", math.MinInt32}, {"2147483647", math.MaxInt32},
		{"-2147483649", 10}, {"2147483648", 10}, {"", 10}, {"-1", -1}, {"0", 0},
		{"+32", 32}, {"3 ", 10}, {"١", 1}, {"𝟙", 10},
	} {
		if got := parseDistanceProperty(tc.value); got != tc.want {
			t.Errorf("distance property %q = %d, want %d", tc.value, got, tc.want)
		}
	}
}
