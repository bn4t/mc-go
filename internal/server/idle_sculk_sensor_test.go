package server

import (
	"fmt"
	"mc-go/internal/world"
	"reflect"
	"testing"
)

func TestSensorFrequencyRestore(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	for _, kind := range []string{"sculk_sensor", "calibrated_sculk_sensor"} {
		for _, test := range []struct {
			tag  string
			want int32
		}{
			{"", 0}, {"{last_vibration_frequency:7}", 7}, {"{last_vibration_frequency:-1}", -1},
			{"{last_vibration_frequency:31}", 31}, {"{}", 0},
		} {
			s.runSetblock("", []string{"8", "-60", "8", kind + test.tag})
			data, ok := s.blockEntitySaveMap(d, pos)
			if !ok || data["id"] != "minecraft:"+kind || data["last_vibration_frequency"] != test.want {
				t.Fatalf("%s%s got %#v", kind, test.tag, data)
			}
			delete(d.sculk, pos)
			if test.want != 0 {
				empty, _ := s.blockEntitySaveMap(d, pos)
				if empty["last_vibration_frequency"] != int32(0) {
					t.Fatalf("%s absent sensor %v", kind, empty)
				}
			}
			s.restoreBlockEntity(d, data)
			after, _ := s.blockEntitySaveMap(d, pos)
			if !reflect.DeepEqual(after, data) {
				t.Errorf("%s%s restore %#v want %#v", kind, test.tag, after, data)
			}
		}
		s.runSetblock("", []string{"8", "-60", "8", fmt.Sprintf(`%s{id:"minecraft:chest",x:99,y:99,z:99,last_vibration_frequency:15}`, kind)})
		data, _ := s.blockEntitySaveMap(d, pos)
		if data["id"] != "minecraft:"+kind || data["x"] != int32(8) || data["last_vibration_frequency"] != int32(15) {
			t.Errorf("source ownership %v", data)
		}
	}
}
