package server

import (
	"math"
	"testing"
)

func TestFireballPowerSavedTypes(t *testing.T) {
	s := simulationTestServer(t)
	for _, kind := range []string{"ghast", "fireball"} {
		e := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType(kind), Living: kind == "ghast", Y: 4})
		for _, l := range []struct {
			raw  any
			want int8
		}{
			{nil, 1}, {"0", 1}, {int8(0), 0}, {int16(257), 1}, {int32(128), -128}, {int64(1<<60 + 3), 3},
			{float32(-.125), -1}, {-128.00001, 127}, {math.Inf(1), -1}, {math.Inf(-1), 0}, {math.NaN(), 0},
		} {
			save := entitySaveMap(e, 0, s.entities).m
			delete(save, "ExplosionPower")
			if l.raw != nil {
				save["ExplosionPower"] = l.raw
			}
			save["explosion_power"] = float32(4)
			s.applyEntitySave(e, save)
			got := entitySaveMap(e, 0, s.entities).m
			if got["ExplosionPower"] != l.want || got["explosion_power"] != nil || e.ExplosionPower != l.want {
				t.Fatal(kind, l, got["ExplosionPower"], got["explosion_power"], e.ExplosionPower)
			}
		}
	}
}

func TestGhastPowerRestart(t *testing.T) {
	seed := nativeSaveTestServer(t)
	d := seed.dimensionByName(dimOverworld)
	want := map[[16]byte]int8{}
	for i, power := range []int8{1, 0, 2, -1} {
		e, ok := seed.summonMobRaw(d, "ghast", .5+float64(5*i), 1, 14.5, false, false)
		if !ok || e.ExplosionPower != 1 {
			t.Fatal("default ghast power")
		}
		e.ExplosionPower = power
		want[e.UUID] = power
	}
	if err := seed.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	restored := nativeSaveTestServer(t)
	restored.WorldDir = seed.WorldDir
	if err := restored.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	for id, power := range want {
		e := restored.entityByUUID(id)
		if e == nil || e.ExplosionPower != power {
			t.Fatal("restored ghast", id, power)
		}
		st := flyerOf(e)
		st.chargeTime = 19
		restored.ghastShootTick(e, st, e.X, 1, .5)
		shots := 0
		for _, ball := range restored.entities.All() {
			if ball.Type == mustEntityType("fireball") && ball.arrowShooter == e.ID {
				shots++
				if got := entitySaveMap(&ball, 0, restored.entities).m["ExplosionPower"]; got != power {
					t.Fatal("shot", id, got, power)
				}
			}
		}
		if shots != 1 {
			t.Fatal("shots", id, shots)
		}
	}
}
