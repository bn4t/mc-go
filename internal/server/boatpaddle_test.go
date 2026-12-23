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
			boat.setBoatPaddles(true, true)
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
			boat.setBoatPaddles(false, true)
			s.vehicleTickStep()
			if boat.PaddleL || boat.PaddleR {
				t.Fatal("nonplayer retained paddles")
			}
			boat.Passengers = nil
		})
	}
}

func TestBoatPaddleDirtyEntries(t *testing.T) {
	s := simulationTestServer(t)
	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld})
	boat.setBoatPaddles(true, false)
	boat.setBoatPaddles(false, true)
	boat.setBoatPaddles(false, true)
	if got := encodeBoatMeta(boat); !bytes.Equal(got, []byte{12, 8, 1, 255}) {
		t.Fatalf("pairing %x", got)
	}
	if got := boat.paddleMetadata(boat.paddleLDirty, boat.paddleRDirty); !bytes.Equal(got, []byte{11, 8, 0, 12, 8, 1, 255}) {
		t.Fatalf("changed entries %x", got)
	}
	s.flushBoatPaddles(boat)
	boat.setBoatPaddles(false, true)
	if boat.paddleLDirty || boat.paddleRDirty {
		t.Fatal("repeat input after flush dirtied paddles")
	}
	boat.setBoatPaddles(false, false)
	if got := boat.paddleMetadata(boat.paddleLDirty, boat.paddleRDirty); !bytes.Equal(got, []byte{12, 8, 0, 255}) {
		t.Fatalf("release %x", got)
	}
}
