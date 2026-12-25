package server

import "testing"

func TestCubeDimensions(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		name        string
		width, eyes float32
		cap         float64
	}{{"slime", .52, .325, 4}, {"magma_cube", .52, .325, 4}, {"sulfur_cube", .49, .175, 2}} {
		id := mustEntityType(tc.name)
		if w, h := spawnAABBDims(tc.name); w != float64(tc.width)*tc.cap || w != h {
			t.Fatalf("%s spawn envelope %v by %v", tc.name, w, h)
		}
		for _, size := range []int32{0, 1, 2, 3, 5, 127} {
			e := &Entity{Type: id, CubeSize: size, Living: true, Baby: tc.name == "sulfur_cube"}
			n := float32(max(1, size))
			side := tc.width * n
			if got := entityBBDims(e); got != [2]float64{float64(side), float64(side)} {
				t.Fatalf("%s size %d box %v want %v", tc.name, size, got, side)
			}
			if got := s.commandSourceEyeHeight(&dataEntity{mob: e}); got != float64(tc.eyes*n) {
				t.Fatalf("%s size %d eye %v", tc.name, size, got)
			}
			e.mobCollisionScale = 1.37
			scaled := float64(side * 1.37)
			if got := entityBBDims(e); got != [2]float64{scaled, scaled} {
				t.Fatalf("%s size %d scaled box %v want %v", tc.name, size, got, scaled)
			}
		}
	}
}
