package server

import (
	"bytes"
	"testing"
)

func TestEmbeddedArrowContacts(t *testing.T) {
	for _, tc := range []struct {
		kind         string
		pierce       int32
		invulnerable bool
		count        int32
	}{
		{"arrow", 0, false, 1}, {"arrow", -1, false, 1}, {"spectral_arrow", 0, false, 1},
		{"spectral_arrow", 1, false, 0}, {"arrow", 2, false, 0}, {"trident", 0, false, 0}, {"arrow", 0, true, 0},
	} {
		s := simulationTestServer(t)
		v := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Dim: dimOverworld, X: 8.5, Y: 136, Z: 8.5, Living: true, Health: 20, MaxHealth: 20, NoAI: true, NoGravity: true, Invulnerable: tc.invulnerable})
		s.entities.Spawn(&Entity{Type: mustEntityType(tc.kind), Dim: dimOverworld, X: 8.5, Y: 136.3, Z: 7.75, MotionZ: 1, arrowPierce: tc.pierce})
		s.arrowTickStep()
		if v.embedded.count != tc.count || v.embedded.delay != 0 || tc.count != 0 && !v.MetaDirty {
			t.Fatal(tc, v.embedded, v.MetaDirty)
		}
	}
}

func TestEmbeddedArrowClock(t *testing.T) {
	e := &Entity{Type: mustEntityType("villager"), Living: true}
	e.embedded.count = 1
	for n := 1; n <= 1720; n++ {
		if n == 18 || n == 36 {
			e.embedded.count++
		}
		before := e.embedded.count
		e.MetaDirty = false
		e.beginLivingTick()
		want := n == 580 || n == 1140 || n == 1720
		if want != e.MetaDirty || want != (e.embedded.count == before-1) {
			t.Fatal(n, before, e.embedded, e.MetaDirty)
		}
	}
	if e.embedded.count != 0 {
		t.Fatal(e.embedded)
	}
	e.embedded = embeddedArrows{count: 2}
	for range 559 {
		if e.embedded.tick() {
			t.Fatal("early removal", e.embedded)
		}
	}
	if !e.embedded.tick() || e.embedded.count != 1 {
		t.Fatal(e.embedded)
	}
}

func TestEmbeddedArrowTracking(t *testing.T) {
	s := simulationTestServer(t)
	e := &Entity{Type: mustEntityType("villager"), Living: true, Health: 20, MaxHealth: 20, AirSupply: 300}
	e.metaSent = snapLivingMeta(e)
	e.metaInited = true
	e.embedded = embeddedArrows{count: 1, delay: 1}
	if p := encodeLivingMetadata(e, nil); !bytes.Contains(p, []byte{12, 1, 1}) {
		t.Fatalf("pairing %x", p)
	}
	if p := encodeLivingMetadataDirty(e, nil); !bytes.Equal(p, []byte{12, 1, 1, 255}) {
		t.Fatalf("first update %x", p)
	}
	if p := encodeLivingMetadataDirty(e, nil); len(p) > 0 {
		t.Fatalf("repeat %x", p)
	}
	s.frozenMountedEffects(e)
	if p := encodeLivingMetadataDirty(e, nil); !bytes.Equal(p, []byte{12, 1, 0, 255}) {
		t.Fatalf("last removal %x", p)
	}
}
