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

func TestPlayerDatFallDistance(t *testing.T) {
	const precise = 0.8125 + 0x1p-26
	for _, tc := range []struct {
		name string
		tag  any
		want float64
	}{
		{name: "native double", tag: float64(precise), want: precise},
		{name: "legacy float", tag: float32(0.625), want: 0.625},
		{name: "integer", tag: int32(2), want: 2},
		{name: "missing"},
		{name: "nonfinite float", tag: float32(math.NaN())},
		{name: "nonfinite double", tag: math.Inf(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := map[string]any{}
			if tc.tag != nil {
				root["fall_distance"] = tc.tag
			}
			p := playerFromDat(root)
			if p.FallDistance != tc.want {
				t.Fatalf("decoded fall_distance = %.17g, want %.17g", p.FallDistance, tc.want)
			}
			if got := playerDatCompound(p)["fall_distance"]; got != tc.want {
				t.Fatalf("written fall_distance = %T %v, want TagDouble %.17g", got, got, tc.want)
			}
		})
	}
}

func TestPlayerDatMotion(t *testing.T) {
	standing := math.Float64frombits(0xbfb41205c28f5c29)
	for _, tc := range []struct {
		name string
		tag  any
		want [3]float64
	}{
		{
			name: "native doubles",
			tag:  nbt.List{Elem: nbt.TagDouble, Items: []any{0.2, standing, -0.4}},
			want: [3]float64{0.2, standing, -0.4},
		},
		{name: "missing"},
		{name: "short", tag: nbt.List{Elem: nbt.TagDouble, Items: []any{1.0, 2.0}}},
		{name: "nonfinite", tag: nbt.List{Elem: nbt.TagDouble, Items: []any{1.0, math.Inf(1), 2.0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := playerFromDat(map[string]any{"Motion": tc.tag})
			if p.Motion != tc.want {
				t.Fatalf("decoded Motion = %v, want %v", p.Motion, tc.want)
			}
			tag, ok := playerDatCompound(p)["Motion"].(nbt.List)
			if !ok || tag.Elem != nbt.TagDouble || len(tag.Items) != 3 {
				t.Fatalf("written Motion = %#v, want three TAG_Double components", tag)
			}
			if got, ok := nbtVec3(tag); !ok || got != tc.want {
				t.Fatalf("written Motion = %v, want %v", tag.Items, tc.want)
			}
		})
	}
}
