package server

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestNativePlayerPositionPresence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		valid bool
	}{
		{"origin", nbt.List{Elem: nbt.TagDouble, Items: []any{0.0, 0.0, 0.0}}, true},
		{"zero height", nbt.List{Elem: nbt.TagDouble, Items: []any{12.5, 0.0, -8.5}}, true},
		{"missing", nil, false},
		{"short list", nbt.List{Elem: nbt.TagDouble, Items: []any{1.0, 2.0}}, false},
		{"wrong type", nbt.List{Elem: nbt.TagInt, Items: []any{int32(1), int32(2), int32(3)}}, false},
		{"nonfinite", nbt.List{Elem: nbt.TagDouble, Items: []any{math.NaN(), 0.0, 1.0}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := map[string]any{"Dimension": dimOverworld}
			if tc.value != nil {
				root["Pos"] = tc.value
			}
			p := playerFromDat(root)
			if p.PositionSaved != tc.valid || p.hasSavedPosition() != tc.valid {
				t.Fatalf("decoded position presence = %t, want %t", p.hasSavedPosition(), tc.valid)
			}
			encoded, present := playerDatCompound(p)["Pos"]
			if present != tc.valid || tc.valid && !reflect.DeepEqual(encoded, tc.value) {
				t.Fatalf("written Pos = %#v, want %#v when valid=%t", encoded, tc.value, tc.valid)
			}
		})
	}
}

func TestCompactPlayerPositionPresence(t *testing.T) {
	encoded, err := json.Marshal(playerPersist{Dim: dimOverworld, PositionSaved: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"current origin", encoded, true},
		{"legacy nonzero height", []byte(`{"dim":"minecraft:overworld","x":8,"y":75,"z":-9}`), true},
		{"legacy missing height", []byte(`{"dim":"minecraft:overworld","x":8,"z":-9}`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p playerPersist
			if err := json.Unmarshal(tc.data, &p); err != nil {
				t.Fatal(err)
			}
			if p.hasSavedPosition() != tc.valid {
				t.Fatalf("compact position presence = %t, want %t", p.hasSavedPosition(), tc.valid)
			}
		})
	}
}
