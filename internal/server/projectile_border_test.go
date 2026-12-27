package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestProjectileBorderFaces(t *testing.T) {
	s := simulationTestServer(t)
	b := s.borderFor(dimOverworld)
	b.centerX, b.centerZ = -10, 8
	b.resize(10, 0)
	type vec = [3]float64
	inside := vec{-10, 130, 8}
	hi := float64(-5) - float64(float32(.00001))
	for _, c := range []struct {
		end, want vec
		face      pdir
		pos       world.Pos
	}{
		{vec{-4, 131, 8}, vec{hi, 131, 8}, pEast, world.Pos{X: -6, Y: 131, Z: 8}},
		{vec{-16, 130.75, 8.5}, vec{-15, 130.75, 8.5}, pWest, world.Pos{X: -15, Y: 130, Z: 8}},
		{vec{-4, 130, 2}, vec{hi, 130, 3}, pNorth, world.Pos{X: -6, Y: 130, Z: 3}},
		{vec{-4, 136, 2}, vec{hi, 136, 3}, pUp, world.Pos{X: -6, Y: 136, Z: 3}},
		{vec{-10, 125, 13}, vec{-10, 125, 12.999990000000253}, pDown, world.Pos{X: -10, Y: 125, Z: 12}},
	} {
		hit, ok := s.projectileBorderHit(dimOverworld, inside, c.end)
		if !ok || hit.miss || hit.loc != c.want || hit.face != c.face || hit.pos != c.pos {
			t.Errorf("end %v hit %+v %v want %+v", c.end, hit, ok, c)
		}
		if _, ok := s.projectileBorderHit(dimNether, inside, c.end); ok {
			t.Fatal("crossed the wrong dimension's border")
		}
		if _, ok := s.projectileBorderHit(dimOverworld, c.end, inside); ok {
			t.Fatal("entering shot blocked")
		}
	}
	for _, x := range []float64{-15, math.Nextafter(-5, -6)} {
		if _, ok := s.projectileBorderHit(dimOverworld, inside, vec{x, 130, 8}); ok {
			t.Fatalf("endpoint %.17g is inside", x)
		}
	}
	for _, x := range []float64{math.Nextafter(-15, -16), -5} {
		if _, ok := s.projectileBorderHit(dimOverworld, inside, vec{x, 130, 8}); !ok {
			t.Fatalf("endpoint %.17g is outside", x)
		}
	}
}
