package server

import (
	"testing"

	"mc-go/internal/nbt"
)

func TestNativeBoatPassengerListMatches(t *testing.T) {
	rider := offlineUUID("LegacyBoatRider")
	inline := map[string]any{"id": "minecraft:player", "UUID": uuidIntArray(rider)}
	list := func(items ...any) nbt.List {
		return nbt.List{Elem: nbt.TagCompound, Items: items}
	}
	foreign := map[string]any{"id": "minecraft:player", "UUID": uuidIntArray(offlineUUID("OtherRider"))}
	mob := map[string]any{"id": "minecraft:pig", "UUID": uuidIntArray(rider)}
	for _, tc := range []struct {
		name       string
		passengers any
		want       bool
	}{
		{"absent", nil, true},
		{"empty", list(), true},
		{"same player", list(inline), true},
		{"foreign player", list(foreign), false},
		{"other entity", list(mob), false},
		{"multiple passengers", list(inline, mob), false},
		{"malformed value", inline, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := map[string]any{}
			if tc.passengers != nil {
				root["Passengers"] = tc.passengers
			}
			if got := nativeBoatPassengerListMatches(root, rider); got != tc.want {
				t.Errorf("passenger list eligibility = %v, want %v", got, tc.want)
			}
		})
	}
}
