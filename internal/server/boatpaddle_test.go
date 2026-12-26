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
	if got := boat.vehicleMetadata(boat.vehicleDirty); !bytes.Equal(got, []byte{11, 8, 0, 12, 8, 1, 255}) {
		t.Fatalf("changed entries %x", got)
	}
	s.flushVehicleMetadata(boat)
	boat.setBoatPaddles(false, true)
	if boat.vehicleDirty != 0 {
		t.Fatal("repeat input after flush dirtied paddles")
	}
	boat.setBoatPaddles(false, false)
	if got := boat.vehicleMetadata(boat.vehicleDirty); !bytes.Equal(got, []byte{12, 8, 0, 255}) {
		t.Fatalf("release %x", got)
	}
}

func TestBoatHurtPairingAndRelease(t *testing.T) {
	s := simulationTestServer(t)
	sess, _ := enforceSession(t, s, "BoatHurt")
	sess.setMode(GameModeSurvival)
	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld})
	boat.setBoatPaddles(true, true)
	s.flushVehicleMetadata(boat)
	s.vehicleHurt(sess, boat, 1)
	if got := encodeBoatMeta(boat); !bytes.Equal(got, []byte{8, 1, 10, 9, 1, 255, 255, 255, 255, 15, 10, 3, 65, 32, 0, 0, 11, 8, 1, 12, 8, 1, 255}) {
		t.Fatalf("late pairing %x", got)
	}
	if boat.vehicleDirty != vehicleHurtTime|vehicleHurtDirection|vehicleDamage {
		t.Fatalf("pending hit after pairing %b", boat.vehicleDirty)
	}
	s.vehicleTickStep()
	if got := boat.vehicleMetadata(boat.vehicleDirty); !bytes.Equal(got, []byte{8, 1, 9, 10, 3, 65, 16, 0, 0, 11, 8, 0, 12, 8, 0, 255}) {
		t.Fatalf("first empty tick %x", got)
	}
	s.flushVehicleMetadata(boat)
	s.vehicleHurt(sess, boat, 1)
	s.flushVehicleMetadata(boat)
	s.vehicleHurt(sess, boat, 1)
	if boat.vehicleDirty != vehicleHurtDirection|vehicleDamage || boat.VehDamage != 29 {
		t.Fatalf("repeat hit fields %b damage %v", boat.vehicleDirty, boat.VehDamage)
	}
}

func TestBoatFrozenMountedHurt(t *testing.T) {
	s := simulationTestServer(t)
	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, VehHurtTime: 1, VehHurtDir: 1, VehDamage: 2})
	s.SetFrozen(true)
	s.frozenMountedScaleCallbacksOwned()
	if boat.vehicleDirty != 0 || boat.VehHurtTime != 1 || boat.VehDamage != 2 {
		t.Fatal("empty boat advanced during freeze")
	}
	frozenScalePlayer(t, s, "HurtA", boat)
	frozenScalePlayer(t, s, "HurtB", boat)
	s.frozenMountedScaleCallbacksOwned()
	if got := encodeBoatMeta(boat); !bytes.Equal(got, []byte{10, 3, 63, 128, 0, 0, 255}) || boat.vehicleDirty != vehicleHurtTime|vehicleDamage {
		t.Fatalf("two riders after one frame %x fields %b", got, boat.vehicleDirty)
	}
	s.frozenTrackerStep()
	s.frozenMountedScaleCallbacksOwned()
	if got := boat.vehicleMetadata(boat.vehicleDirty); !bytes.Equal(got, []byte{10, 3, 0, 0, 0, 0, 255}) || encodeBoatMeta(boat) != nil {
		t.Fatalf("last damage update %x", got)
	}
}
