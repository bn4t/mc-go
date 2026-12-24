package server

import (
	"bytes"
	"maps"
	"testing"
)

// Check every interval of the discrete draws. Sampling a random
// population cannot establish a rare branch deterministically.
func TestAnimalVariantWeights(t *testing.T) {
	genes := map[string]int{}
	for i := range 16 {
		genes[pandaSpawnGene(i)]++
	}
	if !maps.Equal(genes, map[string]int{"normal": 5, "lazy": 1, "worried": 1, "playful": 1, "brown": 2, "weak": 5, "aggressive": 1}) {
		t.Fatalf("panda genes %v", genes)
	}
	sizes := map[string]int{}
	for i := range 95 {
		sizes[salmonSpawnSize(i)]++
	}
	if !maps.Equal(sizes, map[string]int{"small": 30, "medium": 50, "large": 15}) {
		t.Fatalf("salmon sizes %v", sizes)
	}
	for _, tc := range []struct {
		biome string
		want  [6]int
	}{
		{"plains", [6]int{50, 0, 10, 0, 0, 40}},
		{"desert", [6]int{4: 100}},
		{"snowy_plains", [6]int{1: 80, 3: 20}},
		{"grove", [6]int{1: 80, 3: 20}},
		{"frozen_ocean", [6]int{1: 80, 3: 20}},
		{"deep_frozen_ocean", [6]int{50, 0, 10, 0, 0, 40}},
	} {
		var got [6]int
		for i := range 100 {
			got[rabbitSpawnType(tc.biome, i)]++
		}
		if got != tc.want {
			t.Errorf("%s rabbit types %v want %v", tc.biome, got, tc.want)
		}
	}
}

func TestAnimalVariantResetMetadata(t *testing.T) {
	for _, tc := range []struct {
		kind          string
		explicit      map[string]any
		loaded, reset []byte
	}{
		{"llama", map[string]any{"Variant": int32(8), "Strength": int32(10)}, []byte{20, 1, 5, 21, 1, 3, 255}, []byte{20, 1, 1, 21, 1, 0, 255}},
		{"salmon", map[string]any{"type": "small", "FromBucket": int8(1)}, []byte{16, 8, 1, 17, 1, 0, 255}, []byte{16, 8, 0, 17, 1, 1, 255}},
		{"panda", map[string]any{"MainGene": "aggressive", "HiddenGene": "lazy"}, []byte{21, 0, 6, 22, 0, 1, 255}, []byte{21, 0, 0, 22, 0, 0, 255}},
		{"goat", map[string]any{"IsScreamingGoat": int8(1), "HasLeftHorn": int8(0), "HasRightHorn": int8(0)}, []byte{18, 8, 1, 19, 8, 0, 20, 8, 0, 255}, []byte{18, 8, 0, 19, 8, 1, 20, 8, 1, 255}},
		{"parrot", map[string]any{"Variant": int32(6)}, []byte{20, 1, 4, 255}, []byte{20, 1, 0, 255}},
		{"axolotl", map[string]any{"Variant": int32(4), "FromBucket": int8(1)}, []byte{18, 1, 4, 20, 8, 1, 255}, []byte{18, 1, 0, 20, 8, 0, 255}},
	} {
		e := &Entity{Type: mustEntityType(tc.kind), Living: true, Health: 1, AirSupply: mobMaxAirSupply(tc.kind)}
		set := func(data map[string]any) {
			fields := func(key string) any { return data[key] }
			if llamaDecorTypes[tc.kind] {
				loadLlamaTraits(e, fields)
			}
			loadAnimalTraits(e, tc.kind, fields)
		}
		set(nil)
		e.metaInited = true
		e.metaSent = snapLivingMeta(e)
		for _, op := range []struct {
			data map[string]any
			want []byte
		}{
			{tc.explicit, tc.loaded}, {tc.explicit, nil}, {nil, tc.reset}, {nil, nil},
		} {
			e.MetaDirty = false
			set(op.data)
			if got := encodeLivingMetadataDirty(e, nil); !bytes.Equal(got, op.want) || e.MetaDirty != (len(op.want) != 0) {
				t.Fatalf("%s %v: dirty %t update %x, want %x", tc.kind, op.data, e.MetaDirty, got, op.want)
			}
		}
	}
}
