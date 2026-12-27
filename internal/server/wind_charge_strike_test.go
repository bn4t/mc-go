package server

import (
	"fmt"
	"testing"
)

func TestWindChargeSweptContact(t *testing.T) {
	for _, kind := range []string{"wind_charge", "breeze_wind_charge"} {
		s := simulationTestServer(t)
		spawn := func(x, z float64) *Entity {
			return s.entities.Spawn(&Entity{
				Type: mustEntityType("pig"), Dim: dimOverworld, Living: true, Health: 10, MaxHealth: 10, NoAI: true, NoGravity: true, X: x, Y: 132, Z: z,
			})
		}
		// The origin is inside the first pig. The destination lies beyond
		// all three. Only the nearest entry can take the direct hit.
		first, edge, last := spawn(6.5, 10.9499), spawn(10.5, 10.5), spawn(13.5, 10.9499)
		charge := s.entities.Spawn(&Entity{Type: mustEntityType(kind), Dim: dimOverworld, X: 6.5, Y: 132.55, Z: 10.9499, MotionX: 8})
		s.arrowTickStep()
		if _, ok := s.entities.GetPtr(charge.ID); ok || first.Health != 10 || edge.Health != 9 || last.Health != 10 || !edge.HurtMarked {
			t.Fatalf("%s survived=%t health %g/%g/%g marked=%t", kind, ok, first.Health, edge.Health, last.Health, edge.HurtMarked)
		}
		want := "91dc3c0f40ef"
		if kind == "breeze_wind_charge" {
			want = "b1f336494673"
		}
		// A glancing strike adds the direct 0.4 along the shot direction.
		if got := fmt.Sprintf("%x", encodeEntityMotion(1, edge.MotionX, edge.MotionY, edge.MotionZ)[1:]); got != want {
			t.Errorf("%s motion %s want %s", kind, got, want)
		}
	}
}

func TestWindChargeDeflectionFrame(t *testing.T) {
	s := simulationTestServer(t)
	ball := s.entities.Spawn(&Entity{Type: mustEntityType("fireball"), Dim: dimOverworld, X: 10.5, Y: 132.25, Z: 10.5})
	charge := s.entities.Spawn(&Entity{Type: mustEntityType("wind_charge"), Dim: dimOverworld, X: 6.5, Y: 132.55, Z: 10.5, MotionX: 6})
	s.arrowTickStep()
	if _, ok := s.entities.GetPtr(charge.ID); ok || ball.AccelPower != .1 || ball.X != 10.5 || ball.Y != 132.25 || ball.MotionX != .621276079032055 || ball.MotionY != .6834037165599983 {
		t.Fatalf("charge alive %t ball position %g %g motion %g %g power %g", ok, ball.X, ball.Y, ball.MotionX, ball.MotionY, ball.AccelPower)
	}
	s.arrowTickStep()
	if ball.X <= 11 || ball.Y <= 132.9 || ball.MotionX <= .621276079032055 || ball.MotionY <= .6834037165599983 {
		t.Errorf("next flight position %g %g motion %g %g", ball.X, ball.Y, ball.MotionX, ball.MotionY)
	}
}

func TestWindImpulseTravel(t *testing.T) {
	s := simulationTestServer(t)
	p := &Session{}
	e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, javaPlayer: p, HurtMarked: true, Grounded: true, MotionX: .4, MotionY: .4})
	p.supportMotionPending = supportMotionOnDescent
	s.entities.applyWindImpulse(e.ID, [3]float64{.25, .75, -.5})
	if v, ok := s.entities.playerTravelMotion(e.ID); !ok || v != [3]float64{.65, 1.15, -.5} || !e.Grounded || p.supportMotionPending != supportMotionNone || p.trackedBodyEntityID != e.ID {
		t.Fatalf("travel %v active=%t ground=%t pending=%d tracked=%d", v, ok, e.Grounded, p.supportMotionPending, p.trackedBodyEntityID)
	}
	s.entities.SetMotion(e.ID, 0, 0, 0)
	if _, ok := s.entities.playerTravelMotion(e.ID); ok {
		t.Fatal("independent velocity did not end wind travel")
	}
}
