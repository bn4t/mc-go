package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestPlayerPortalSize(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := &Session{server: s}
	p.collisionScale = .25
	p.sneaking = true
	check := func(width, height float64) {
		t.Helper()
		w, h := s.playerPortalSize(p)
		if w != width || h != height || p.collisionScale != .25 {
			t.Fatalf("portal size %g,%g cached scale %g want %g,%g and .25", w, h, p.collisionScale, width, height)
		}
	}
	check(.6000000238418579, 1.7999999523162842)
	e := s.entities.Spawn(&Entity{Pose: 5, AttrBase: map[string]float64{"scale": .25}, AttrMods: map[string]map[string]attrMod{"scale": {"add": {value: .25}, "total": {value: 3, op: 2}}}})
	p.setEntityID(e.ID)
	// A replacement resets the cached collision scale. Model a later
	// attribute change after the previous collision frame at scale .25.
	p.collisionScale = .25
	check(1.2000000476837158, 3)
	e.Pose = 3
	check(1.2000000476837158, 1.2000000476837158)
	e.Pose = 0
	e.AttrMods = nil
	e.AttrBase["scale"] = 33
	check(9.600000381469727, 28.799999237060547)
	e.Pose = 2
	check(.20000000298023224, .20000000298023224)
}

func TestPortalRelativeEdges(t *testing.T) {
	r := portalRect{min: world.Pos{X: -15, Y: -8, Z: 4}, width: 3, height: 5}
	for _, tc := range []struct {
		xAxis                              bool
		x, y, z, width, height, across, up float64
	}{
		{true, -14, -6, 4.125, 1, 1, .25, .5},
		{false, -14.875, -6, 5, 1, 1, .25, .5},
		{true, -15, -10, 4.875, 1, 1, 0, 0},
		{false, -14.875, -3, 7, 1, 1, 1, 1},
		{true, -15, -5, 4, 3, 5, .5, 0},
		{false, -15, -3, 6, 4, 6, .5, 0},
	} {
		a, u := portalRelative(r, tc.xAxis, tc.x, tc.y, tc.z, tc.width, tc.height)
		if a != tc.across || u != tc.up {
			t.Errorf("relative %+v got %g,%g", tc, a, u)
		}
	}
}
