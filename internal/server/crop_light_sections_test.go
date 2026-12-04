package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestCropLitColdOpaqueSectionAndEdits(t *testing.T) {
	d := columnFactsDimension(t, dimOverworld, -64, 80, func(world.Pos) world.Block { return world.Air })
	s := columnFactsServer(d)
	probe := world.Pos{X: -17, Y: -61, Z: -1}
	roof := world.Pos{X: probe.X, Y: -1, Z: probe.Z}
	d.w.SetBlock(roof, world.Stone)
	key := randSectionKey{dim: d.name, x: -2, z: -1}
	for key.y = 0; key.y < 3; key.y++ {
		s.sectionFlags(d, key)
	}

	if s.cropLit(d, probe) {
		t.Fatal("known clear sections concealed the distant cold roof")
	}
	if flags, warm := s.sectionFlagsWarm(key); !warm || flags&secOpaque == 0 {
		t.Fatalf("roof section flags = %d, warm = %v", flags, warm)
	}
	key.y = 4
	if _, warm := s.sectionFlagsWarm(key); warm {
		t.Fatal("query classified a section above the obstructing roof")
	}

	for _, edit := range []struct {
		state world.Block
		lit   bool
	}{{world.Air, true}, {world.Stone, false}, {world.Air, true}} {
		s.setSilentBlock(d, roof, edit.state)
		if got := s.cropLit(d, probe); got != edit.lit {
			t.Fatalf("lit after owned roof edit to %d = %v, want %v", edit.state, got, edit.lit)
		}
	}

	neighbor := world.Pos{X: roof.X - 1, Y: roof.Y, Z: roof.Z}
	s.setSilentBlock(d, neighbor, world.Stone)
	if !s.cropLit(d, probe) {
		t.Fatal("a neighboring roof shaded the probe column")
	}
	// The section stays opaque because of the neighboring roof. Reads of
	// the probe column must still see block edits in that opaque section.
	d.w.SetBlock(roof, world.Stone)
	if s.cropLit(d, probe) {
		t.Fatal("opaque section did not read its live column")
	}
	d.w.SetBlock(roof, world.Air)
	if !s.cropLit(d, probe) {
		t.Fatal("removed roof still shaded the live column")
	}
}

func TestCropLitDimensionBounds(t *testing.T) {
	probe := world.Pos{X: -1, Y: -66, Z: -17}
	belowWorld := world.Pos{X: probe.X, Y: -65, Z: probe.Z}
	aboveWorld := world.Pos{X: probe.X, Y: -31, Z: probe.Z}
	d := columnFactsDimension(t, dimOverworld, -64, 33, func(p world.Pos) world.Block {
		if p == belowWorld || p == aboveWorld {
			return world.Stone
		}
		return world.Air
	})
	other := columnFactsDimension(t, dimEnd, -64, 33, func(world.Pos) world.Block { return world.Air })
	s := columnFactsServer(d, other)

	if s.cropLit(d, probe) {
		t.Fatal("below-world section skipped its opaque block")
	}
	probe.Y = belowWorld.Y
	if !s.cropLit(d, probe) {
		t.Fatal("query included its starting cell or a block beyond the dimension top")
	}

	last := world.Pos{X: probe.X, Y: aboveWorld.Y - 1, Z: probe.Z}
	d.w.SetBlock(last, world.Stone)
	if s.cropLit(d, probe) {
		t.Fatal("query skipped a cold roof in the final partial section")
	}
	if !s.cropLit(other, probe) {
		t.Fatal("roof in a different dimension shaded the probe")
	}
	probe.Y = last.Y
	if !s.cropLit(d, probe) {
		t.Fatal("query at the final world cell checked above the dimension")
	}
	other.skylight = false
	if s.cropLit(other, probe) {
		t.Fatal("skyless dimension reported skylight")
	}
}
