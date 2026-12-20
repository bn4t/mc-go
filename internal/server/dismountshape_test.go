package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestDismountLandingBounds(t *testing.T) {
	s := simulationTestServer(t)
	s.simulationAction(func() {
		d := s.dims[dimOverworld]
		base := world.Pos{Y: 10, Z: 1}
		bounds := [2]float64{.6, 1.8}
		check := func(cell world.Pos, wantY float64, wantOK bool) {
			t.Helper()
			y, ok := dismountLanding(d, cell, .5, 1.7722768119620014, bounds)
			if ok != wantOK || ok && y != wantY {
				t.Fatalf("cell %v: got (%g,%t), want (%g,%t)", cell, y, ok, wantY, wantOK)
			}
		}
		slab, ok := world.WithProperty(world.BlockStateMust("stone_slab"), "type", "bottom")
		if !ok {
			t.Fatal("missing bottom slab")
		}
		d.w.SetBlock(base, slab)
		check(base, 10.5, true)
		check(above(base), 0, false)
		// The edge of a boat rider extends into the next column.
		neighbor := world.Pos{Y: 10, Z: 2}
		d.w.SetBlock(neighbor, world.Stone)
		check(base, 0, false)
		d.w.SetBlock(neighbor, slab)
		check(base, 10.5, true)
		d.w.SetBlock(base, world.BlockStateMust("oak_fence"))
		check(base, 0, false)
		check(above(base), 11.5, true)
	})
}
