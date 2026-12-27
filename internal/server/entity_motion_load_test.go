package server

import (
	"math"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestEntityMotionRestore(t *testing.T) {
	vec := func(x, y, z float64) nbt.List { return nbt.List{Elem: nbt.TagDouble, Items: []any{x, y, z}} }
	for _, name := range []string{"wind_charge", "breeze_wind_charge", "item", "pig", "minecart", "oak_boat"} {
		t.Run(name, func(t *testing.T) {
			s := simulationTestServer(t)
			d := s.dimensionByName(dimOverworld)
			original := vec(math.Nextafter(-10, -11), .123456789, 10)
			record := map[string]any{"id": "minecraft:" + name, "UUID": []int32{1, 2, 3, 4}, "Pos": vec(8.5, 132, 8.5), "Motion": original}
			if name == "item" {
				record["Item"] = map[string]any{"id": "minecraft:paper", "count": int32(1)}
			}
			e := s.restoreEntityRecordOwned(d, record)
			if e == nil {
				t.Fatal("record was not restored")
			}
			check := func(want nbt.List) {
				t.Helper()
				got := entitySaveMap(e, s.gameTime(), s.entities).m["Motion"]
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("saved motion %v want %v", got, want)
				}
			}
			check(vec(0, .123456789, 10))
			if original.Items[0] != math.Nextafter(-10, -11) {
				t.Fatal("restore modified the input vector")
			}
			for _, c := range []struct {
				raw  any
				want nbt.List
			}{
				{[]int64{-10, 42, 9, 1}, vec(-10, 0, 9)},
				{[]byte{0xfe, 0xff, 0x80}, vec(-2, -1, 0)},
				{vec(math.Inf(-1), math.NaN(), -10), vec(0, 0, -10)},
				{nbt.List{Elem: nbt.TagDouble, Items: []any{.5, 1.}}, vec(0, 0, 0)},
			} {
				save := entitySaveMap(e, s.gameTime(), s.entities).m
				save["Motion"] = c.raw
				s.applyEntitySave(e, save)
				check(c.want)
			}
		})
	}
}
