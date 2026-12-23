package server

import (
	"bytes"
	"testing"
)

func TestBoatPaddleRelease(t *testing.T) {
	s := simulationTestServer(t)
	rider := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld})
	cow := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Living: true, Dim: dimOverworld})
	for _, name := range []string{"oak_boat", "oak_chest_boat", "bamboo_raft", "bamboo_chest_raft"} {
		t.Run(name, func(t *testing.T) {
			boat := s.entities.Spawn(&Entity{Type: mustEntityType(name), Dim: dimOverworld, X: .5, Y: -60, Z: .5})
			s.setBoatPaddles(boat, true, true)
			boat.Passengers = []int32{rider.ID}
			s.vehicleTickStep()
			if got := encodeBoatMeta(boat); !bytes.Equal(got, []byte{11, 8, 1, 12, 8, 1, 255}) {
				t.Fatalf("occupied pairing %x", got)
			}
			boat.Passengers = nil
			boat.Dormant = true
			s.vehicleTickStep()
			if !boat.PaddleL || !boat.PaddleR {
				t.Fatal("dormant boat released paddles")
			}
			boat.Dormant = false
			s.vehicleTickStep()
			if got := encodeBoatMeta(boat); got != nil {
				t.Fatalf("unoccupied pairing %x", got)
			}
			boat.Passengers = []int32{cow.ID}
			s.setBoatPaddles(boat, false, true)
			s.vehicleTickStep()
			if boat.PaddleL || boat.PaddleR {
				t.Fatal("nonplayer retained paddles")
			}
			boat.Passengers = nil
		})
	}
}
