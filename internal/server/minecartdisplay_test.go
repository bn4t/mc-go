package server

import (
	"fmt"
	"reflect"
	"testing"
)

func TestMinecartDisplayTransitions(t *testing.T) {
	const name = "chest_minecart"
	e := &Entity{Type: mustEntityType(name)}
	check := func(in map[string]any, pair, delta string) {
		t.Helper()
		e.loadCartDisplay(name, in)
		if got := fmt.Sprintf("%x", encodeMinecartMetadata(e, name)); got != pair {
			t.Fatalf("pair %v got %s want %s", in, got, pair)
		}
		prepareMinecartMetadata(e)
		if got := fmt.Sprintf("%x", e.dataSync); got != delta {
			t.Fatalf("changes %v got %s want %s", in, got, delta)
		}
		e.dataSync = nil
		prepareMinecartMetadata(e)
		if len(e.dataSync) != 0 {
			t.Fatalf("repeated %v: %x", in, e.dataSync)
		}
	}
	check(nil, "", "")
	air := map[string]any{"DisplayState": map[string]any{"Name": "air"}}
	check(air, "0b0f00ff", "0b0f00ff")
	check(air, "0b0f00ff", "")
	check(nil, "", "0b0f00ff")
	stone := map[string]any{"DisplayState": map[string]any{"Name": "minecraft:stone"}, "DisplayOffset": int32(6)}
	check(stone, "0b0f010c0106ff", "0b0f010c0106ff")
	stone["DisplayOffset"] = int32(8)
	check(stone, "0b0f01ff", "0c0108ff")
	stone["DisplayState"] = map[string]any{"Name": "example:stone"}
	check(stone, "", "0b0f00ff")
}

func TestMinecartDisplayFields(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset int32
	}{
		{"chest_minecart", 8}, {"hopper_minecart", 1}, {"minecart", 6}, {"furnace_minecart", 6}, {"tnt_minecart", 6}, {"command_block_minecart", 6}, {"spawner_minecart", 6},
	} {
		e := &Entity{Type: mustEntityType(tc.name)}
		for _, value := range []any{nil, "123", int32(tc.offset), int8(0), 3.5, -1.1, int64(15)} {
			fields := map[string]any{"DisplayState": map[string]any{"Name": "oak_stairs", "Properties": map[string]any{"facing": "south", "half": "bogus", "waterlogged": "true", "extra": "bad"}}, "DisplayOffset": value}
			e.loadCartDisplay(tc.name, fields)
			saved := map[string]any{}
			e.saveCartDisplay(tc.name, saved)
			want := map[string]any{"DisplayState": map[string]any{"Name": "minecraft:oak_stairs", "Properties": map[string]any{"facing": "south", "half": "bottom", "shape": "straight", "waterlogged": "true"}}}
			switch value {
			case int8(0):
				want["DisplayOffset"] = int32(0)
			case 3.5:
				want["DisplayOffset"] = int32(3)
			case -1.1:
				want["DisplayOffset"] = int32(-2)
			case int64(15):
				want["DisplayOffset"] = int32(15)
			}
			if !reflect.DeepEqual(saved, want) {
				t.Fatalf("%s value %v saved %v want %v", tc.name, value, saved, want)
			}
		}
	}
}

func TestVehicleCommandExtensions(t *testing.T) {
	s := nativeSaveTestServer(t)
	for _, name := range []string{"minecart", "oak_boat", "command_block_minecart", "hopper_minecart"} {
		e := s.entities.Spawn(&Entity{Type: mustEntityType(name), Dim: dimOverworld})
		saved := entitySaveMap(e, s.gameTime(), s.entities).m
		saved["NativeExtension"] = int32(71)
		s.applyEntitySave(e, saved)
		edit := entitySaveMap(e, s.gameTime(), s.entities).m
		edit["Unrecognized"] = int32(8)
		edit["DisplayState"] = map[string]any{"Name": "air"}
		edit["DisplayOffset"] = int32(30)
		s.applyVehicleCommand(e, edit)
		got := entitySaveMap(e, s.gameTime(), s.entities).m
		if got["NativeExtension"] != int32(71) || got["Unrecognized"] != nil {
			t.Fatalf("%s extension handling %v", name, got)
		}
		_, state := got["DisplayState"]
		_, offset := got["DisplayOffset"]
		if state != isMinecartName(name) || offset != state {
			t.Fatalf("%s display %v", name, got)
		}
	}
}
