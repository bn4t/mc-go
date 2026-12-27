package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestWindChargeNativeActivation(t *testing.T) {
	seed := nativeSaveTestServer(t)
	root := world.DimensionDir(seed.WorldDir, dimOverworld)
	key := [2]int32{-1, 0}
	id := []int32{-1, 2, 3, 6}
	owner := []int32{9, -33, 8, 4}
	vec := func(x, y, z float64) nbt.List { return nbt.List{Elem: nbt.TagDouble, Items: []any{x, y, z}} }
	live := map[string]any{"id": "minecraft:breeze_wind_charge", "UUID": id, "Pos": vec(-.5, 132, .5), "Motion": vec(.5, 0, 0), "Owner": owner, "acceleration_power": .125, "HasBeenShot": int8(0)}
	passenger := map[string]any{"id": "minecraft:pig", "UUID": []int32{1, 8, 7, 13}, "Pos": vec(-.5, 132, .5)}
	opaque := map[string]any{"id": "minecraft:wind_charge", "UUID": []int32{5, 6, 7, 8}, "Pos": vec(-.5, 132, .5), "Passengers": nbt.List{Elem: nbt.TagCompound, Items: []any{passenger}}, "sentinel": int16(31)}
	if err := world.SaveEntityRegions(root, map[[2]int32][]map[string]any{key: {live, opaque}}); err != nil {
		t.Fatal(err)
	}
	s := nativeSaveTestServer(t)
	s.WorldDir = seed.WorldDir
	d := s.dims[dimOverworld]
	if err := s.restoreEntities(d); err != nil {
		t.Fatal(err)
	}
	s.parkNativeRootsOwned()
	e := s.entityByUUID(uuidFromInts(id))
	if e == nil || !e.Dormant || !e.awaitingColumn || e.Living || e.HasBeenShot || e.LeftOwner || e.AccelPower != .125 || e.Data != 0 {
		t.Fatal("pending shot")
	}
	check := func(where [2]int32, x, v float64, fired, removed bool) {
		t.Helper()
		if err := s.saveEntityRegions(d); err != nil {
			t.Fatal(err)
		}
		records, err := world.LoadEntityRegionChunks(root)
		if err != nil {
			t.Fatal(err)
		}
		count, kept := 0, 0
		for chunk, rows := range records {
			for _, row := range rows {
				if reflect.DeepEqual(row, opaque) && chunk == key {
					kept++
					continue
				}
				count++
				left, shot := any(nil), int8(0)
				if fired {
					left, shot = int8(1), 1
				}
				if chunk != where || row["id"] != live["id"] || !reflect.DeepEqual(row["UUID"], id) || !reflect.DeepEqual(row["Owner"], owner) || !reflect.DeepEqual(row["Pos"], vec(x, 132, .5)) || !reflect.DeepEqual(row["Motion"], vec(v, 0, 0)) || row["acceleration_power"] != .125 || row["LeftOwner"] != left || row["HasBeenShot"] != shot {
					t.Fatalf("saved in %v, expected %v at %g speed %g fired %t: %#v", chunk, where, x, v, fired, row)
				}
			}
		}
		if kept != 1 || count > 1 || (count == 0) != removed {
			t.Fatalf("owned %d opaque %d removed %t", count, kept, removed)
		}
	}
	s.activateNativeWindowOwned(d, [][2]int{{0, 0}})
	s.arrowTickStep()
	check(key, -.5, .5, false, false)
	s.activateNativeWindowOwned(d, [][2]int{{-1, 0}})
	s.arrowTickStep()
	if e.Dormant || e.awaitingColumn || e.TicksLived != 1 {
		t.Fatal("first flight")
	}
	check([2]int32{}, .125, .625, true, false)
	s.entities.Remove(e.ID)
	check([2]int32{}, 0, 0, false, true)
}
