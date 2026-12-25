package server

import (
	"encoding/hex"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

func TestItemMotionInputs(t *testing.T) {
	for _, tc := range []struct {
		input any
		want  [3]float64
	}{
		{[]byte{251, 1, 4}, [3]float64{-5, 1, 4}},
		{[]int32{1, 2, 3, 4}, [3]float64{1, 2, 3}},
		{[]int64{10, 11, -10}, [3]float64{10, 0, -10}},
		{nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": float32(.1)}, map[string]any{"": int16(-2)}, map[string]any{"": float64(1.5)}}}, [3]float64{float64(float32(.1)), -2, 1.5}},
		{nbt.List{Elem: nbt.TagDouble, Items: []any{.01, -.02}}, [3]float64{}},
		{nil, [3]float64{}},
	} {
		e := &Entity{MotionX: 3, MotionY: 4, MotionZ: 5}
		e.loadItemMotion(tc.input)
		if got := [3]float64{e.MotionX, e.MotionY, e.MotionZ}; got != tc.want {
			t.Fatalf("motion %v got %v want %v", tc.input, got, tc.want)
		}
	}
}

func TestItemMotionPairing(t *testing.T) {
	for _, tc := range []struct {
		x, y, z float64
		wire    string
	}{
		{0, 0, 0, "00"},
		{.123456789, -.000081, -.092521, "313f7426fffa"},
		{.00003051, 0, 0, "00"},
		{.00003052, 0, 0, "01007ffefffe"},
		{5, 7.77, -10, "feff0001c6e602"},
	} {
		e := &Entity{ID: 9, Type: mustEntityType("item"), MotionX: tc.x, MotionY: tc.y, MotionZ: tc.z, VX: 1, VY: 2, VZ: 3}
		r := protocol.NewPacketReader(encodeSpawn(e))
		r.VarInt()
		r.UUID()
		r.VarInt()
		for range 3 {
			r.Double()
		}
		b, err := r.Read(r.Remaining() - 4)
		if err != nil || hex.EncodeToString(b) != tc.wire {
			t.Fatalf("motion %v got %x err %v", tc, b, err)
		}
	}
}
