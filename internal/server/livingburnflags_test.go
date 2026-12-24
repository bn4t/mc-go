package server

import (
	"bytes"
	"testing"
)

func TestLivingBurnFlagPack(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	pig := s.entities.Spawn(&Entity{Living: true, Type: mustEntityType("pig"), Health: 10, MaxHealth: 10, AirSupply: 300, Silent: true, FireTicks: 20, X: .5, Y: -60, Z: .5})
	assertBody := func(label string, got []byte, want ...byte) {
		t.Helper()
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: %x want %x", label, got, want)
		}
	}
	check := func(label string, want ...byte) {
		t.Helper()
		assertBody(label, encodeLivingMetadataDirty(pig, nil), want...)
	}
	assertBody("pair", encodeLivingMetadata(pig, nil), 4, 8, 1, 9, 3, 0x41, 0x20, 0, 0, 0xff)
	check("first replay", 4, 8, 1, 9, 3, 0x41, 0x20, 0, 0, 0xff)
	s.mobBurnFrame(pig, "pig")
	if pig.FireTicks != 19 || pig.Health != 9 || !pig.MetaDirty {
		t.Fatalf("burn state %d hp %g dirty %t", pig.FireTicks, pig.Health, pig.MetaDirty)
	}
	check("ignition with damage", 0, 0, 1, 9, 3, 0x41, 0x10, 0, 0, 0xff)
	assertBody("late pair", encodeLivingMetadata(pig, nil), 0, 0, 1, 4, 8, 1, 9, 3, 0x41, 0x10, 0, 0, 0xff)
	check("no duplicate")
	pig.Silent = false
	check("unmute", 4, 8, 0, 0xff)
	s.broadcastMobSharedFlags(pig.ID, true, true)
	check("synchronous glow has already reached the tracker")
	pig.FireTicks = 0
	s.mobBurnFrame(pig, "pig")
	check("glow survives extinguish", 0, 0, 0x40, 0xff)
	pig.FireTicks = 1
	s.mobBurnFrame(pig, "pig")
	check("one tick cannot relight")
}

func TestFireResistanceOnBurnFrame(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		name   string
		expiry int64
		health float32
	}{{"active", 2, 10}, {"expired", 0, 9}, {"infinite", -1, 10}} {
		t.Run(tc.name, func(t *testing.T) {
			pig := s.entities.Spawn(&Entity{Living: true, Type: mustEntityType("pig"), Health: 10, MaxHealth: 10, AirSupply: 300, FireTicks: 20, X: .5, Y: -60, Z: .5})
			mobAddEffect(pig, effectFireResistance, 0, tc.expiry, 0)
			s.mobBurnFrame(pig, "pig")
			if pig.Health != tc.health || pig.FireTicks != 19 || pig.livingFlags != 1 {
				t.Fatalf("hp %g fire %d flags %x", pig.Health, pig.FireTicks, pig.livingFlags)
			}
		})
	}
}
