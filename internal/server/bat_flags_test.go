package server

import (
	"bytes"
	"testing"
)

func TestBatFlagsByte(t *testing.T) {
	m := NewManager()
	for flags := range 256 {
		e := m.Spawn(&Entity{Type: mustEntityType("bat"), Living: true, Health: 6, MaxHealth: 6})
		loadAnimalTraits(e, "bat", func(key string) any {
			if key == "BatFlags" {
				return int8(flags)
			}
			return nil
		})
		before := []byte{9, 3, 0x40, 0xc0, 0, 0}
		after := append(bytes.Clone(before), 16, 0, byte(flags), 255)
		pair := after
		if flags == 0 {
			pair = append(before, 255)
		}
		if got := encodeLivingMetadata(e, nil); !bytes.Equal(got, pair) {
			t.Fatalf("flags %d pairing %x want %x", flags, got, pair)
		}
		if got := encodeLivingMetadataDirty(e, nil); !bytes.Equal(got, after) {
			t.Fatalf("flags %d first update %x want %x", flags, got, after)
		}
		if got := encodeLivingMetadataDirty(e, nil); len(got) != 0 {
			t.Fatalf("flags %d repeated %x", flags, got)
		}
		if got := entitySaveMap(e, 0, m).m["BatFlags"]; got != int8(flags) {
			t.Fatalf("flags %d saved %#v", flags, got)
		}
	}
}

func TestBatRestAndDamage(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"bat", "7", "-53.65", "8", "{BatFlags:-1b,NoAI:1b,Invulnerable:1b,Motion:[0.125d,0.25d,0.125d]}"})
	var bat *Entity
	for _, e := range s.entities.Live() {
		if e.Type == mustEntityType("bat") {
			bat = e
		}
	}
	if bat == nil || bat.BatFlags != 255 {
		t.Fatal("missing resting bat")
	}
	s.mobTickStep()
	if bat.Y != -53.89999997615814 || bat.MotionX != 0 || bat.MotionY != 0 || bat.MotionZ != 0 {
		t.Fatalf("rest position %v with motion %g/%g/%g", bat.Y, bat.MotionX, bat.MotionY, bat.MotionZ)
	}
	s.damageMob(bat, 1, "generic", nil, nil)
	if bat.BatFlags != 255 || bat.Health != 6 {
		t.Fatalf("invulnerable bat flags %02x health %g", bat.BatFlags, bat.Health)
	}
	bat.Invulnerable = false
	snapshot := *bat
	s.damageMob(&snapshot, 1, "generic", nil, nil)
	if bat.BatFlags != 254 || bat.Health != 5 {
		t.Fatalf("hurt bat flags %02x health %g", bat.BatFlags, bat.Health)
	}
	bat.MotionX, bat.MotionY, bat.MotionZ = .125, .25, .125
	s.mobTickStep()
	if bat.MotionX != .125 || bat.MotionY != .15 || bat.MotionZ != .125 {
		t.Fatalf("awake motion %g/%g/%g", bat.MotionX, bat.MotionY, bat.MotionZ)
	}
}
