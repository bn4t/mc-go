package server

import (
	"math"
	"testing"
)

func TestDefaultSpawnRecordChange(t *testing.T) {
	var s Server
	zero := math.Float32frombits(1 << 31)
	for i, tc := range []struct {
		dimension  string
		y          int
		yaw, pitch float32
		changed    bool
	}{
		{"", 2047, 0, 0, true},
		{dimOverworld, 2047, 0, 0, false},
		{dimOverworld, 2047, zero, 0, true},
		{dimOverworld, 2047, zero, zero, true},
		{dimOverworld, 2047, zero, zero, false},
		{dimOverworld, 2047, 0, zero, true},
		{dimOverworld, 2047, 0, 0, true},
		{dimOverworld, -2049, 0, 0, true},
		{"minecraft:the_end", -2049, 0, 0, true},
	} {
		at := [3]int{-7, tc.y, -12}
		if got := s.setWorldSpawnSettings(tc.dimension, at, tc.yaw, tc.pitch); got != tc.changed {
			t.Errorf("step %d changed=%t want %t", i, got, tc.changed)
		}
		dim, pos, yaw, pitch, have := s.worldSpawnSettings()
		wantDim := tc.dimension
		if wantDim == "" {
			wantDim = dimOverworld
		}
		if !have || dim != wantDim || pos != at || math.Float32bits(yaw) != math.Float32bits(tc.yaw) || math.Float32bits(pitch) != math.Float32bits(tc.pitch) {
			t.Fatalf("step %d record %s %v %08x %08x", i, dim, pos, math.Float32bits(yaw), math.Float32bits(pitch))
		}
	}
}
