package server

import (
	"strings"
	"testing"

	"mc-go/internal/nbt"
)

func TestPassengerQueryPath(t *testing.T) {
	for path, want := range map[string]bool{
		"Passengers":                  true,
		"Passengers[]":                true,
		"Passengers[-1]":              true,
		`"Passengers"[0].Passengers`:  true,
		"Passengers[0].Passengers[1]": true,
		`Passengers[{id:"minecraft:cow"}].Passengers[]`: true,
		"Passengers[0].Pos":                             false,
		"Passengers[0].Brain":                           false,
		"CustomData.Passengers":                         false,
		"Passengers[0].Tags[0]":                         false,
		"Passengers[0][1]":                              false,
		"Passengers.Passengers":                         false,
	} {
		steps, ok := readNBTPath(path, true)
		if !ok || passengerPath(steps) != want {
			t.Errorf("%q parsed %t want passenger record %t", path, ok, want)
		}
	}
	if passengerPath(nil) {
		t.Fatal("empty path selects the root")
	}
}

func TestPassengerQueryOrder(t *testing.T) {
	// These three keys collide even at the larger capacity used for a
	// complete cow. Arbitrary compounds still use their ordinary ordering.
	fields := map[string]any{"Invulnerable": int8(0), "FallFlying": int8(0), "ForcedAge": int32(0)}
	list := nbt.List{Elem: nbt.TagCompound, Items: []any{fields, fields}}
	saved := map[string]any{"Passengers": list}
	const entity = "{Invulnerable: 0b, FallFlying: 0b, ForcedAge: 0}"
	const plain = "{FallFlying: 0b, ForcedAge: 0, Invulnerable: 0b}"
	for _, tc := range []struct {
		v     any
		seq   []string
		match string
		count int
	}{
		{fields, passengerSaveSeq, entity, 1},
		{list, passengerSaveSeq, entity, 2},
		{saved, entitySaveSeq, entity, 2},
		{saved, passengerSaveSeq, entity, 2},
		{saved, nil, plain, 2},
		{saved, equipmentFieldOrder, plain, 2},
		{map[string]any{"Brain": fields}, entitySaveSeq, plain, 1},
	} {
		text := component{extra: nbtPrettyElemsSeq(tc.v, tc.seq)}.plain()
		if n := strings.Count(text, tc.match); n != tc.count {
			t.Errorf("%s has %d copies of %s want %d", text, n, tc.match, tc.count)
		}
	}
}
