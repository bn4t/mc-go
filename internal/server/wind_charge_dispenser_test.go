package server

import (
	"math"
	"mc-go/internal/world"
	"testing"
)

func TestWindDispenserFlight(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	p := world.Pos{X: -17, Y: 136, Z: -1}
	st := ItemStack{ID: world.ItemIDs["wind_charge"], Count: 3}
	for face, delta := range rsOff {
		s.spawnDispensedProjectile(d, p, rsDir(face), "wind_charge", st)
		shots := s.entities.Live()
		if len(shots) != 1 {
			t.Fatalf("face %d shots %d", face, len(shots))
		}
		e := shots[0]
		if e.Type != mustEntityType("wind_charge") || !e.Item.Empty() || e.HasProjOwner || e.Data != 0 || e.AccelPower != 0 || e.HasBeenShot || e.LeftOwner {
			t.Fatalf("face %d launch state", face)
		}
		start := [3]float64{-16.5, 136.5, -.5}
		dir := [3]float64{float64(delta.X), float64(delta.Y), float64(delta.Z)}
		v := [3]float64{e.MotionX, e.MotionY, e.MotionZ}
		pos := [3]float64{e.X, e.Y, e.Z}
		for j, a := range dir {
			if pos[j] != start[j]+a || math.Abs(v[j]-a) > .11485000000000001 {
				t.Fatalf("face %d position %v velocity %v", face, pos, v)
			}
			pos[j] += v[j]
		}
		s.arrowTickStep()
		if [3]float64{e.X, e.Y, e.Z} != pos || [3]float64{e.MotionX, e.MotionY, e.MotionZ} != v || !e.HasBeenShot || !e.LeftOwner {
			t.Fatalf("face %d first step", face)
		}
		s.entities.Remove(e.ID)
	}
}
