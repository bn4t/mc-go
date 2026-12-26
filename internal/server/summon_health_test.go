package server

import (
	"math"
	"testing"
)

// Exercise the implicit attribute path as well as the paths that load
// a base from the supplied list, a size, or a decoded owner.
func TestTaggedHealthBounds(t *testing.T) {
	for _, tc := range []struct {
		kind, health, fields string
		want                 float32
	}{
		{"cow", "1007f", "", 10},
		{"cow", "9.25d", "", 9.25},
		{"cow", "'7'", "", 10},
		{"cow", "-4b", "", 0},
		{"cow", "-0.0f", "", 0},
		{"cow", "1e-35f", "", 1e-35},
		{"cow", "true", "", 1},
		{"cow", "99f", `,attributes:[{id:"minecraft:max_health",base:13d}]`, 13},
		{"cow", "{}", `,attributes:[{id:"minecraft:max_health",base:13d}]`, 13},
		{"zombie", "99d", ",attributes:[]", 20},
		{"slime", "1007f", ",Size:3", 16},
		{"magma_cube", "1007f", "", 1},
		{"wolf", "1007f", ",Owner:[I;1,2,3,4]", 8},
		{"horse", "1007f", "", 53},
		{"armor_stand", "1007f", "", 20},
	} {
		s := nativeSaveTestServer(t)
		enforceSession(t, s, "P")
		tag := "{NoAI:1b,NoGravity:1b,Health:" + tc.health + tc.fields + "}"
		s.runSummon("P", []string{tc.kind, "3", "-59", "7", tag})
		seen := 0
		for _, e := range s.entities.All() {
			if name, _ := EntityTypeName(e.Type); name != tc.kind {
				continue
			}
			seen++
			if math.Float32bits(e.Health) != math.Float32bits(tc.want) {
				t.Fatalf("%s%s got %g want %g", tc.kind, tag, e.Health, tc.want)
			}
		}
		if seen != 1 {
			t.Fatalf("%s%s saw %d", tc.kind, tag, seen)
		}
	}
}
