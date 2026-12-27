package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestShaftContactLayers(t *testing.T) {
	type vec = [3]float64
	for _, tc := range []struct {
		start, end vec
		count      int
	}{
		{vec{6.5, 136.5, 6.5}, vec{12.5, 136.5, 12.5}, 3},
		{vec{6.5, 136.5, 6.51}, vec{12.5, 136.5, 12.51}, 3},
		{vec{6.5, 136.5, 7}, vec{12.5, 136.5, 13}, 5},
		{vec{6.5, 136.5, 6.1}, vec{12.5, 136.5, 12.1}, 5},
		{vec{12.5, 136.5, 12.5}, vec{6.5, 136.5, 6.5}, 5},
		{vec{6.5, 136.5, 12.5}, vec{12.5, 136.5, 6.5}, 3},
		{vec{12.5, 136.5, 6.5}, vec{6.5, 136.5, 12.5}, 5},
		{vec{6.5, 136.5, 6.5}, vec{12.5, 136.5, 9.5}, 1},
		{vec{6.5, 134, 6.5}, vec{12.5, 139, 12.5}, 2},
	} {
		seen := map[world.Pos]bool{}
		cells := map[int]bool{}
		walkShaftCells(tc.start, tc.end, func(step int, p world.Pos) {
			if seen[p] {
				t.Fatalf("%v -> %v duplicate %v", tc.start, tc.end, p)
			}
			seen[p] = true
			if p.X >= 8 && p.X <= 10 && p.Z >= 8 && p.Z <= 10 && p.Y == 136 {
				cells[step] = true
			}
		})
		if len(cells) != tc.count {
			t.Errorf("%v -> %v layers %v want %d", tc.start, tc.end, cells, tc.count)
		}
	}
}

func TestShaftPowderEndpoints(t *testing.T) {
	// One block at the destination or one step behind, as measured
	// separately in otherwise empty flight corridors.
	from := [3]float64{6.5, 136.5, 6.5}
	for _, tc := range []struct {
		dx, dy, dz  int
		end, behind bool
	}{
		{6, 6, 6, false, true},
		{7, 7, 7, false, false},
		{8, 8, 8, false, false},
		{9, 9, 9, false, false},
		{10, 10, 10, false, false},
		{9, 9, 10, true, false},
		{10, 0, 10, true, false},
		{9, 0, 9, true, true},
		{8, 0, 8, true, true},
		{9, 4, 9, false, false},
		{10, 5, 10, false, false},
		{10, 6, 10, false, false},
		{10, 7, 10, true, false},
		{10, 8, 10, true, false},
		{10, 9, 10, false, false},
		{9, 7, 9, true, false},
		{8, 6, 8, true, false},
		{8, 8, 9, true, false},
		{7, 8, 8, true, false},
		{10, 10, 0, true, false},
		{0, 10, 10, true, false},
		{10, 10, 6, true, false},
	} {
		to := [3]float64{from[0] + float64(tc.dx), from[1] + float64(tc.dy), from[2] + float64(tc.dz)}
		end := world.Pos{X: 6 + tc.dx, Y: 136 + tc.dy, Z: 6 + tc.dz}
		prev := world.Pos{X: 6 + max(tc.dx-1, 0), Y: 136 + max(tc.dy-1, 0), Z: 6 + max(tc.dz-1, 0)}
		var last, behind bool
		walkShaftCells(from, to, func(step int, p world.Pos) {
			if step > 16 {
				t.Fatal("past travel budget", step)
			}
			last = last || p == end
			behind = behind || p == prev
		})
		if last != tc.end || behind != tc.behind {
			t.Errorf("%v reached destination %t preceding %t", tc, last, behind)
		}
	}
}
