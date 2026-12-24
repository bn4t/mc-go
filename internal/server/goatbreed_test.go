package server

import (
	"math"
	"mc-go/internal/world"
	"testing"
)

func TestGoatKidTraits(t *testing.T) {
	loud := goatTraits{Screaming: true, MissingLeft: true}
	quiet := goatTraits{MissingRight: true}
	for _, tc := range []struct {
		first bool
		roll  float64
		want  bool
	}{
		{true, .99, true}, {false, .02, false}, {false, math.Nextafter(.02, 0), true},
	} {
		got := goatKidTraits(loud, quiet, tc.first, tc.roll)
		if got != (goatTraits{Screaming: tc.want}) {
			t.Errorf("first=%v roll=%g got %+v", tc.first, tc.roll, got)
		}
	}
}

func goatTestPair(t *testing.T) (*Server, *Entity, *Entity) {
	t.Helper()
	s := simulationTestServer(t)
	typ, _ := EntityTypeID("goat")
	spawn := func(x float64) *Entity {
		return s.entities.Spawn(&Entity{Type: typ, Living: true, Health: 10, Dim: dimOverworld, X: x, Y: 90, Z: .5, InLove: 500})
	}
	s.clock.count = 100
	a, b := spawn(.5), spawn(1.5)
	a.courtship.senseAt = 100
	return s, a, b
}

func TestGoatMateSensor(t *testing.T) {
	s, a, b := goatTestPair(t)
	b.X = 3.5
	a.courtship.senseAt = 101
	if s.goatBreedStep(a) {
		t.Fatal("goat paired before first scan")
	}
	s.clock.count++
	w := s.dimWorld(a.Dim)
	wall := world.Pos{X: 2, Y: 91, Z: 0}
	w.SetBlock(wall, world.Stone)
	if s.goatBreedStep(a) {
		t.Fatal("paired through wall")
	}
	w.SetBlock(wall, world.Air)
	s.clock.count += 19
	if s.goatBreedStep(a) {
		t.Fatal("unexpected scan at 19 ticks")
	}
	b.X = 1.5
	b.NoAI = true
	s.clock.count++
	if !s.goatBreedStep(a) || b.courtship.partner != a.ID || a.courtship.partner != b.ID || b.courtship.due != 0 {
		t.Fatalf("NoAI partner failed, %+v %+v", a.courtship, b.courtship)
	}
	if d := a.courtship.due - s.clock.count; d < 60 || d > 109 {
		t.Fatalf("birth delay %d", d)
	}
}

func TestGoatCourtshipInterrupted(t *testing.T) {
	for _, tc := range []string{"damage", "panic", "removed", "expired", "range", "vertical", "late"} {
		t.Run(tc, func(t *testing.T) {
			s, a, b := goatTestPair(t)
			if !s.goatBreedStep(a) {
				t.Fatal("missing pair")
			}
			s.clock.count = a.courtship.due
			switch tc {
			case "damage":
				b.InLove = 0
			case "panic":
				a.PanicActive = true
			case "removed":
				s.entities.Remove(b.ID)
			case "expired":
				a.InLove = 0
			case "range":
				b.X = a.X + 3
			case "vertical":
				b.X = a.X
				b.Y = a.Y + 3
			case "late":
				s.clock.count++
			}
			s.goatBreedStep(a)
			if a.courtship.partner != 0 || a.courtship.due != 0 || b.Age != 0 || a.Age != 0 || tc != "removed" && b.courtship.partner != 0 {
				t.Fatalf("stale target or birth after %s, %+v %+v ages %d %d", tc, a.courtship, b.courtship, a.Age, b.Age)
			}
		})
	}
}

func TestGoatCourtshipDeadline(t *testing.T) {
	s, a, b := goatTestPair(t)
	a.Goat.Screaming, b.Goat.Screaming = true, true
	a.Goat.MissingLeft, b.Goat.MissingRight = true, true
	if !s.goatBreedStep(a) || !s.goatBreedStep(b) {
		t.Fatal("missing pair")
	}
	due := a.courtship.due
	s.clock.count = due - 1
	if !s.goatBreedStep(a) || a.Age != 0 || a.courtship.due != due {
		t.Fatal("early birth or deadline changed")
	}
	s.clock.count++
	if !s.goatBreedStep(a) || a.Age != 5999 || b.Age != 6000 || a.InLove != 0 || b.InLove != 0 || a.courtship.partner != 0 || b.courtship.partner != 0 {
		t.Fatalf("birth ages %d %d love %d %d targets %+v %+v", a.Age, b.Age, a.InLove, b.InLove, a.courtship, b.courtship)
	}
	kids := 0
	for _, kid := range s.entities.Live() {
		if kid.Type == a.Type && kid.Baby {
			kids++
			if kid.Age != -24000 || kid.Goat != (goatTraits{Screaming: true}) {
				t.Errorf("age %d traits %+v", kid.Age, kid.Goat)
			}
		}
	}
	if kids != 1 {
		t.Fatalf("%d kids", kids)
	}
}
