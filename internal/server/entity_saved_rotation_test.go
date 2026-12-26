package server

import (
	"math"
	"testing"

	"mc-go/internal/nbt"
)

func TestSavedEntityRotation(t *testing.T) {
	for _, tc := range []struct {
		value      any
		yaw, pitch float32
		valid      bool
	}{
		{[]byte{145, 123}, -111, 90, true},
		{[]int32{390, 80, 999}, 30, 80, true},
		{[]int64{900, 450}, 180, 90, true},
		{nbt.List{Elem: nbt.TagDouble, Items: []any{123456789.0, 45.5}}, 192, 45.5, true},
		{nbt.List{Elem: nbt.TagFloat, Items: []any{float32(-435.25), float32(-380)}}, -75.25, -20, true},
		{[]int32{-720, -360}, 0, 0, true},
		{[]int32{2}, 0, 0, false},
		{nbt.List{Elem: nbt.TagString, Items: []any{"7", "3"}}, 0, 0, false},
		{nil, 0, 0, false},
	} {
		v, ok := loadedEntityRotation(tc.value)
		if ok != tc.valid || math.Float32bits(v[0]) != math.Float32bits(tc.yaw) || math.Float32bits(v[1]) != math.Float32bits(tc.pitch) {
			t.Fatalf("rotation %#v decoded %v %v want [%v %v] %v", tc.value, v, ok, tc.yaw, tc.pitch, tc.valid)
		}
	}
}

func TestSummonedEntityRotation(t *testing.T) {
	for _, kind := range []string{"cow", "armor_stand", "minecart", "oak_boat", "arrow", "snowball", "firework_rocket", "fireball", "end_crystal", "evoker_fangs", "block_display"} {
		s := nativeSaveTestServer(t)
		enforceSession(t, s, "P")
		s.runSummon("P", []string{kind, "7", "-59", "8", "{NoAI:1b,Rotation:[I;-435,340],Tags:[angle]}"})
		seen := 0
		for _, e := range s.entities.All() {
			name, _ := EntityTypeName(e.Type)
			if name != kind {
				continue
			}
			seen++
			head := float32(0)
			if e.Living {
				head = -75
			}
			if e.Yaw != -75 || e.Pitch != 90 || e.HeadYaw != head {
				t.Fatalf("%s has yaw %f pitch %f head %f", kind, e.Yaw, e.Pitch, e.HeadYaw)
			}
			if kind == "minecart" && e.CartYawO != e.Yaw {
				t.Fatalf("cart previous yaw %v", e.CartYawO)
			}
		}
		if seen != 1 {
			t.Fatalf("%s saw %d", kind, seen)
		}
	}
}
