package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestActiveRandomColumn(t *testing.T) {
	s, d := newRandomTickDispatchFixture(t, 1, [][2]float64{{0, 0}, {16, 0}})
	key := [2]int{0, 0}
	sec := randSectionKey{dim: d.name, x: 0, y: 1, z: 0}
	for k := range s.randomTickTargets(d) {
		for i := range d.sections() {
			s.cacheSectionFlags(d, randSectionKey{dim: d.name, x: k[0], z: k[1], y: i}, 0)
		}
	}
	s.randomTickDimension(d, 1)
	active := d.randomArea.chunks[key]
	if active.centers != 2 || len(active.flags) == 0 {
		t.Fatal("missing shared column")
	}
	check := func(at int, warm bool) {
		t.Helper()
		column := d.randomArea.chunks[key]
		if len(column.flags) == 0 || &column.flags[0] != &active.flags[0] {
			t.Fatal("lost live reference")
		}
		i, ok := s.nextRandomTickSection(column.flags, 0, d.sections(), true)
		if i != at || ok != warm {
			t.Fatal("stale mask", i, ok, at, warm)
		}
	}
	check(d.sections(), false)
	s.sessions.Delete(int64(2))
	s.randomTickTargets(d)
	if d.randomArea.chunks[key].centers != 1 {
		t.Fatal("overlap not removed")
	}
	s.cacheSectionFlags(d, sec, secTickable)
	check(1, true)
	s.invalidateRandomTickSection(d, world.Pos{Y: d.minY + 16})
	check(1, false)
	s.cacheSectionFlags(d, sec, 0)
	check(d.sections(), false)
	s.sessions.Delete(int64(1))
	s.randomTickTargets(d)
	if d.randomArea.chunks != nil {
		t.Fatal("vacated references retained")
	}
}
