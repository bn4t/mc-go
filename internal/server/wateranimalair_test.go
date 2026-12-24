package server

import (
	"bytes"
	"testing"
)

func TestWaterAnimalAirRefillBoundaries(t *testing.T) {
	for _, name := range []string{"axolotl", "nautilus", "dolphin"} {
		if got := mobIncreaseAirSupply(name, 32767); got != mobMaxAirSupply(name) {
			t.Fatalf("%s helper overflow%d", name, got)
		}
	}
	s := simulationTestServer(t)
	entityViewer(t, s, 776, "AirBoundary")
	s.simulationAction(func() {
		for _, name := range []string{"axolotl", "nautilus"} {
			e := s.entities.Spawn(&Entity{Type: mustEntityType(name), Dim: dimOverworld, X: 2, Y: -60, Z: 2, Living: true, Health: 20, MaxHealth: 20, NoAI: true, NoGravity: true})
			e.AirSupply = 32767
			s.mobTickStep()
			if e.AirSupply != 32767 {
				t.Fatalf("%s overmax supply changed%d", name, e.AirSupply)
			}
		}
	})
}

// The initial snapshot uses the species maximum as a baseline. A
// tracker that saw a lower value must still send the return to full.
func TestMobAirMetadataBaseline(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		full  int16
		reset []byte
	}{
		{"axolotl", 6000, []byte{1, 1, 0xf0, 0x2e, 0xff}},
		{"dolphin", 4800, []byte{1, 1, 0xc0, 0x25, 0xff}},
		{"nautilus", 300, []byte{1, 1, 0xac, 2, 0xff}},
		{"cow", 300, []byte{1, 1, 0xac, 2, 0xff}},
	} {
		for _, initial := range []int16{tc.full, 1} {
			e := &Entity{Type: mustEntityType(tc.kind), Living: true, Health: 2, AirSupply: initial}
			pair := []byte{9, 3, 0x40, 0, 0, 0, 0xff}
			if initial != tc.full {
				pair = append([]byte{1, 1, 1}, pair...)
			}
			pack := encodeLivingMetadata(e, nil)
			if !bytes.Equal(pack, pair) {
				t.Errorf("%s Air=%d pairing %x", tc.kind, initial, pack)
			}
			if got := encodeLivingMetadataDirty(e, nil); !bytes.Equal(got, pair) {
				t.Errorf("%s Air=%d first %x want %x", tc.kind, initial, got, pair)
			}
			e.AirSupply = tc.full
			var dirty []byte
			if initial != tc.full {
				dirty = tc.reset
			}
			if got := encodeLivingMetadataDirty(e, nil); !bytes.Equal(got, dirty) {
				t.Errorf("%s reset %x want %x", tc.kind, got, dirty)
			}
			if got := encodeLivingMetadataDirty(e, nil); got != nil {
				t.Errorf("%s repeated %x", tc.kind, got)
			}
		}
	}
}
