package server

import (
	"bytes"
	"testing"
)

// Native observations distinguish pairing's true value from the pending
// post-load dirty true value, and retain an explicit false on reset.
func TestEntityNoGravityMetadataLifecycle(t *testing.T) {
	for _, kind := range []string{"cow", "armor_stand", "item", "oak_boat", "vex"} {
		t.Run(kind, func(t *testing.T) {
			e := &Entity{Type: mustEntityType(kind), NoGravity: true}
			if got := withEntityBaseMetadata(nil, e, false); !bytes.Equal(got, []byte{5, 8, 1, 255}) {
				t.Fatalf("pair%v", got)
			}
			if got := withEntityBaseMetadata(nil, e, true); !bytes.Equal(got, []byte{5, 8, 1, 255}) {
				t.Fatalf("postload dirty%v", got)
			}
			if got := withEntityBaseMetadata(nil, e, true); got != nil {
				t.Fatalf("clean emitted%v", got)
			}
			e.setNoGravity(false)
			if got := withEntityBaseMetadata(nil, e, true); !bytes.Equal(got, []byte{5, 8, 0, 255}) {
				t.Fatalf("reset%v", got)
			}
			e.setNoGravity(false)
			if got := withEntityBaseMetadata(nil, e, true); got != nil {
				t.Fatalf("repeat reset%v", got)
			}
			e.setNoGravity(true)
			family := []byte{0, 0, 0, 255}
			if got := withEntityBaseMetadata(family, e, true); !bytes.Equal(got, []byte{5, 8, 1, 0, 0, 0, 255}) {
				t.Fatalf("merged restore%v", got)
			}
			if got := withEntityBaseMetadata(nil, e, false); !bytes.Equal(got, []byte{5, 8, 1, 255}) {
				t.Fatalf("late pair%v", got)
			}
			if got := withEntityBaseMetadata(nil, e, true); got != nil {
				t.Fatalf("pair dirtied global state%v", got)
			}
		})
	}
}

func TestBoatBaseMetadataLifecycle(t *testing.T) {
	s := simulationTestServer(t)
	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld})
	flags := map[string]any{"Silent": int8(1), "NoGravity": int8(1), "NoAI": int8(1)}
	s.applyEntitySave(boat, flags)
	if boat.NoAI || !boat.hasBaseMetadataChange() || len(boat.dataSync) != 0 {
		t.Fatalf("boat retained mob state or lost base flags: NoAI=%t data=%x", boat.NoAI, boat.dataSync)
	}
	s.setBoatPaddles(boat, true, false)
	want := []byte{4, 8, 1, 5, 8, 1, 11, 8, 1, 255}
	if got := withEntityBaseMetadata(encodeBoatMeta(boat), boat, false); !bytes.Equal(got, want) {
		t.Fatalf("pairing %x want %x", got, want)
	}
	if got := withEntityBaseMetadata(nil, boat, true); !bytes.Equal(got, []byte{4, 8, 1, 5, 8, 1, 255}) || boat.hasBaseMetadataChange() {
		t.Fatalf("initial dirty entries %x", got)
	}
	s.applyEntitySave(boat, flags)
	if boat.hasBaseMetadataChange() {
		t.Fatal("identical load dirtied flags")
	}
	delete(flags, "Silent")
	s.applyEntitySave(boat, flags)
	if got := withEntityBaseMetadata(nil, boat, true); !bytes.Equal(got, []byte{4, 8, 0, 255}) {
		t.Fatalf("silent reset %x", got)
	}
}
