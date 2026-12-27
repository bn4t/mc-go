package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestVehicleResidualTravel(t *testing.T) {
	for _, tc := range []struct {
		want, got [3]float64
		move      bool
	}{
		{[3]float64{.0001, 0, 0}, [3]float64{.0001, 0, 0}, true},
		{[3]float64{.0001, -.04, 0}, [3]float64{.0001, 0, 0}, false},
		{[3]float64{.0001, -.04, .0004}, [3]float64{.0001, 0, .0004}, true},
	} {
		if applyClippedTravel(tc.want, tc.got) != tc.move {
			t.Fatal(tc)
		}
	}
}

func TestBoatGroundLayer(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dimensionByName(dimOverworld)
	stone, _ := world.BlockState("stone")
	ice, _ := world.BlockState("ice")
	d.w.SetBlock(world.Pos{X: 3, Y: 134, Z: 4}, ice)
	d.w.SetBlock(world.Pos{X: 4, Y: 134, Z: 4}, stone)
	e := &Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: 4, Y: 135, Z: 4.5}
	want := float64((float32(.98) + float32(.6)) / 2)
	if drag, air := s.boatDryDrag(d, e, .6875); air || drag != want {
		t.Fatalf("mixed supports %.17g want %.17g", drag, want)
	}
	e.Y = 135.001
	if drag, air := s.boatDryDrag(d, e, .6875); !air || drag != float64(float32(.9)) {
		t.Fatal("no contact", drag)
	}
}
