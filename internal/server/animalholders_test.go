package server

import (
	"bytes"
	"testing"
)

// Check every key and numeric ID against the registry packets sent to
// the client. Loading any valid key must also round trip to a native
// namespaced string, including entries with registry ID zero.
func TestAnimalHolderRegistries(t *testing.T) {
	cfg, err := javaConfigFor(776)
	if err != nil {
		t.Fatal(err)
	}
	for key, byType := range map[string]map[string]map[string]int32{
		"variant": holderVariantIDs, "sound_variant": holderSoundVariantIDs,
	} {
		for kind, choices := range byType {
			registry := "minecraft:" + kind + "_" + key
			entries := cfg.entries[registry]
			if len(entries) != len(choices) {
				t.Fatalf("%s has %d registered keys and %d choices", registry, len(entries), len(choices))
			}
			for name, want := range choices {
				full := "minecraft:" + name
				if id, ok := entries[full]; !ok || id != want {
					t.Fatalf("%s %s got %d registered %t, want %d", registry, name, id, ok, want)
				}
				e := &Entity{Type: mustEntityType(kind), Living: true, Health: 1, AirSupply: mobMaxAirSupply(kind)}
				load := func(v any) {
					e.MetaDirty = false
					loadAnimalTraits(e, kind, func(field string) any {
						if field == key {
							return v
						}
						return nil
					})
					if got := entitySaveMap(e, 0, nil).m[key]; got != full {
						t.Fatalf("%s.%s after %#v got %#v, want %s", kind, key, v, got, full)
					}
				}
				load(name)
				for _, v := range []any{full, nil, "other:" + name, "invalid", int32(0)} {
					load(v)
					if e.MetaDirty {
						t.Fatalf("%s.%s redundant update after %#v", kind, key, v)
					}
				}
			}
		}
	}
}

func TestZombieNautilusVariant(t *testing.T) {
	for _, biome := range []string{"plains", "warm_ocean", "lukewarm_ocean", "deep_lukewarm_ocean", "ocean"} {
		want := "temperate"
		if biome == "warm_ocean" {
			want = "warm"
		}
		if got := rollSpawnVariant("zombie_nautilus", biome); got != want {
			t.Fatalf("%s variant %s want %s", biome, got, want)
		}
	}
	e := &Entity{Type: mustEntityType("zombie_nautilus"), Living: true, Health: 1, AirSupply: 300}
	base := encodeLivingMetadata(e, nil)
	e.metaInited = true
	e.metaSent = snapLivingMeta(e)
	e.VariantName = "warm"
	want := []byte{21, 32, 1, 255}
	if got := encodeLivingMetadata(e, nil); !bytes.HasSuffix(got, want) {
		t.Fatalf("warm pairing %x", got)
	}
	if got := encodeLivingMetadataDirty(e, nil); !bytes.Equal(got, want) {
		t.Fatalf("warm update %x", got)
	}
	e.VariantName = "temperate"
	if got := encodeLivingMetadata(e, nil); !bytes.Equal(got, base) {
		t.Fatalf("temperate pairing %x, want %x", got, base)
	}
	if got := encodeLivingMetadataDirty(e, nil); !bytes.Equal(got, []byte{21, 32, 0, 255}) {
		t.Fatalf("temperate update %x", got)
	}
}
