package server

import "testing"

func TestProjectilePowerSavedTypes(t *testing.T) {
	s := simulationTestServer(t)
	for _, name := range []string{"fireball", "small_fireball", "dragon_fireball", "wither_skull", "wind_charge", "breeze_wind_charge"} {
		e := s.entities.Spawn(&Entity{Type: mustEntityType(name), Dim: dimOverworld, Y: -45})
		check := func(stage string, want float64) {
			t.Helper()
			saved := entitySaveMap(e, 0, s.entities).m["acceleration_power"]
			if e.AccelPower != want || saved != want {
				t.Fatalf("%s %s acceleration %v saved %#v want %v", name, stage, e.AccelPower, saved, want)
			}
		}
		check("default", .1)
		for _, tc := range []struct {
			raw  string
			tag  any
			want float64
		}{
			{"0d", float64(0), 0}, {"0.025f", float32(.025), float64(float32(.025))},
			{"-0.0125d", float64(-.0125), -.0125}, {"2b", int8(2), 2}, {"-3s", int16(-3), -3}, {"4", int32(4), 4}, {"5L", int64(5), 5},
		} {
			e.readSummonPower(&snbtTag{kind: snbtCompound, vals: map[string]*snbtTag{"acceleration_power": {kind: snbtNumber, num: tc.raw}}})
			check("summon "+tc.raw, tc.want)
			save := entitySaveMap(e, 0, s.entities).m
			delete(save, "acceleration_power")
			s.applyEntitySave(e, save)
			check("removed", .1)
			save["acceleration_power"] = tc.tag
			s.applyEntitySave(e, save)
			check("reloaded "+tc.raw, tc.want)
		}
	}
}
