package server

import (
	"math"
	"testing"

	"mc-go/internal/nbt"
)

func TestPlayerDatFloatingFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		root map[string]any
		want [4]float32 // yaw, pitch, health, experience progress
	}{
		{
			name: "native floats",
			root: map[string]any{
				"Rotation": nbt.List{Elem: nbt.TagFloat, Items: []any{float32(176.25), float32(14.5)}},
				"Health":   float32(14.75),
				"XpP":      math.Float32frombits(0x3e8ba2e7),
			},
			want: [4]float32{176.25, 14.5, 14.75, math.Float32frombits(0x3e8ba2e7)},
		},
		{
			name: "integral values",
			root: map[string]any{
				"Rotation": nbt.List{Elem: nbt.TagInt, Items: []any{int32(-90), int32(11)}},
				"Health":   int16(14),
				"XpP":      int8(1),
			},
			want: [4]float32{-90, 11, 14, 1},
		},
		{
			name: "nonfinite values",
			root: map[string]any{
				"Rotation": nbt.List{Elem: nbt.TagDouble, Items: []any{math.NaN(), math.MaxFloat64}},
				"Health":   math.Inf(-1),
				"XpP":      float32(math.NaN()),
			},
			want: [4]float32{0, 0, 20, 0},
		},
		{name: "missing values", want: [4]float32{0, 0, 20, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := playerFromDat(tc.root)
			if got := [4]float32{p.Yaw, p.Pitch, p.Health, p.XPProgress}; got != tc.want {
				t.Fatalf("loaded yaw, pitch, health and XP progress = %v, want %v", got, tc.want)
			}
		})
	}
}
