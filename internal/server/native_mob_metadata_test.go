package server

import (
	"bytes"
	"testing"
)

func TestSavedMobFirstReset(t *testing.T) {
	s := nativeSaveTestServer(t)
	pig, ok := s.summonMobRawSpawn(s.dims[dimOverworld], "pig", 8.5, 8, 9.5, false, false)
	if !ok {
		t.Fatal("pig summon failed")
	}
	cow, ok := s.summonMobRawSpawn(s.dims[dimOverworld], "cow", 8.5, 9, 9.5, false, false)
	if !ok {
		t.Fatal("cow summon failed")
	}
	cow.Riding = pig.ID
	pig.Passengers = []int32{cow.ID}
	for _, e := range []*Entity{pig, cow} {
		e.NoAI = true
		e.Silent = true
		e.Health = 7
	}
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	next := nativeSaveTestServer(t)
	next.WorldDir = s.WorldDir
	if err := next.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	for _, original := range []*Entity{pig, cow} {
		e := tagBodyByUUID(t, next, original.UUID)
		if !e.NoAI || !e.Silent || e.Health != 7 {
			t.Fatalf("entity %d missing saved flags or health", e.ID)
		}
		e.NoAI = false
		if raw := encodeLivingMetadataDirty(e, nil); !bytes.Equal(raw, []byte{15, 0, 0, 255}) {
			t.Errorf("entity %d first reset %x", e.ID, raw)
		}
		if raw := encodeLivingMetadataDirty(e, nil); len(raw) != 0 {
			t.Errorf("entity %d duplicate reset %x", e.ID, raw)
		}
	}
}
