package server

import "testing"

func TestMobNoGravityHoldAndRelease(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	for i, ticks := range []int{0, 1, 2, 5, 13} {
		e, ok := s.summonMobRawSpawn(d, "zombie", float64(i)*4+.5, -47, .5, false, false)
		if !ok {
			t.Fatal("zombie summon failed")
		}
		e.setNoGravity(true)
		for j := 0; j < ticks; j++ {
			s.mobMoveStep(e, d.w)
			if e.Y != -47 || e.MotionY != 0 || e.FallDist != 0 || e.Grounded {
				t.Fatalf("held tick %d: y=%g dy=%g distance=%g ground=%t", j+1, e.Y, e.MotionY, e.FallDist, e.Grounded)
			}
		}
		e.setNoGravity(false)
		for j := 0; j < 34 && !e.Grounded; j++ {
			s.mobMoveStep(e, d.w)
		}
		if e.Y != -60 || !e.Grounded || e.FallDist != 0 || e.Health != 10 {
			t.Fatalf("after %d held ticks: y=%g ground=%t distance=%g health=%g", ticks, e.Y, e.Grounded, e.FallDist, e.Health)
		}
	}
}
