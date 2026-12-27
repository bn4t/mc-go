package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestDispenserLaunchSettings(t *testing.T) {
	p := world.Pos{X: -17, Y: 132, Z: -1}
	noise := [3]float64{.125, -.75, .375}
	for _, l := range []struct {
		kind          string
		power, spread float64
		up            [3]float64
	}{
		{"arrow", 1.100000023841858, .103365, [3]float64{-16.5, 133.3, -.5}},
		{"spectral_arrow", 1.100000023841858, .103365, [3]float64{-16.5, 133.3, -.5}},
		{"snowball", 1.100000023841858, .103365, [3]float64{-16.5, 133.3, -.5}},
		{"egg", 1.100000023841858, .103365, [3]float64{-16.5, 133.3, -.5}},
		{"experience_bottle", 1.375, .0516825, [3]float64{-16.5, 133.3, -.5}},
		{"splash_potion", 1.375, .0516825, [3]float64{-16.5, 133.3, -.5}},
		{"lingering_potion", 1.375, .0516825, [3]float64{-16.5, 133.3, -.5}},
		{"wind_charge", 1, .11485000000000001, [3]float64{-16.5, 133.5, -.5}},
		{"small_fireball", 1, .11485000000000001, [3]float64{-16.5, 133.5, -.5}},
		{"firework_rocket", .5, .0172275, [3]float64{-16.5, 133.00000999999975, -.5}},
	} {
		at, v := dispenserLaunch(l.kind, p, rsUp, noise)
		if at != l.up {
			t.Fatal(l.kind, "up", at, l.up)
		}
		if _, straight := dispenserLaunch(l.kind, p, rsEast, [3]float64{}); straight != [3]float64{l.power, 0, 0} {
			t.Fatal(l.kind, "speed", straight, l.power)
		}
		for j, a := range noise {
			axis := 0.
			if j == 1 {
				axis = 1
			}
			if want := (axis + a*l.spread) * l.power; math.Abs(v[j]-want) > 1e-15 {
				t.Fatal(l.kind, "axis", j, v[j], want)
			}
		}
	}
}

func TestDispenserProjectileStack(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	p := world.Pos{X: -17, Y: 132, Z: -1}
	for _, item := range []string{"arrow", "spectral_arrow", "tipped_arrow", "snowball", "egg", "blue_egg", "brown_egg", "experience_bottle", "splash_potion", "lingering_potion", "fire_charge", "firework_rocket"} {
		st := ItemStack{ID: world.ItemIDs[item], Count: 3}
		if item == "splash_potion" || item == "lingering_potion" {
			st.Count = 1
		}
		name := dispenseProjectileEntity[item]
		s.spawnDispensedProjectile(d, p, rsNorth, name, st)
		shots := s.entities.Live()
		if len(shots) != 1 {
			t.Fatal(item, "shot count", len(shots))
		}
		e := shots[0]
		if e.Type != mustEntityType(name) || e.HasProjOwner || e.Data != 0 {
			t.Fatal(item, "owner or type")
		}
		if shaftType(e.Type) {
			if e.arrowPickup != 1 || e.arrowItem != item || len(e.dataSync) != 0 {
				t.Fatal(item, "pickup", e.arrowPickup, e.arrowItem, e.dataSync)
			}
		} else {
			if e.Item.Count != 1 || e.Item.ID != st.ID || len(e.dataSync) == 0 {
				t.Fatal(item, e.Item, e.dataSync)
			}
		}
		if e.Yaw != flightAngle(e.MotionX, e.MotionZ) || e.Pitch != flightAngle(e.MotionY, math.Sqrt(e.MotionX*e.MotionX+e.MotionZ*e.MotionZ)) {
			t.Fatal(item, "initial heading", e.Yaw, e.Pitch)
		}
		s.entities.Remove(e.ID)
	}
}
