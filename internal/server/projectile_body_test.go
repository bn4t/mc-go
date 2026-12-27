package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestProjectileBodyOrder(t *testing.T) {
	s := simulationTestServer(t)
	makeBody := func(x float64) *Entity {
		return s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("villager"), Living: true, Health: 20, MaxHealth: 20, X: x, Y: 136, Z: -8.5, NoAI: true})
	}
	far := makeBody(-5.5)
	near := makeBody(-8.5)
	makeBody(-11.5)
	tied := makeBody(-8.5)
	for _, kind := range []string{"snowball", "experience_bottle", "shulker_bullet", "fireball", "dragon_fireball", "wither_skull"} {
		for _, test := range []struct {
			from, to, z float64
			steps       int32
			want        *Entity
			x           float64
		}{
			{-11.5, -3, -8.5, 1, near, -8.800000011920929},
			{-8.5, -3, -8.5, 1, far, -5.800000011920929},
			{-11.5, -8.800000011920929, -8.5, 1, nil, -8.800000011920929},
			{-11.5, -3, -8.9, 1, nil, -3},
			{-11.5, -3, -8.9, 4, near, -8.900000013411045},
			{-11.5, -3, -9.09, 8, near, -9.100000023841858},
			{-11.5, -3, -9.11, 18, nil, -3},
		} {
			e := &Entity{Type: mustEntityType(kind), Dim: dimOverworld, X: test.to, Y: 136.5, Z: test.z, TicksLived: test.steps}
			got, player := s.firstProjectileBody(e, test.from, 136.5, test.z, false)
			if got != test.want || player != nil || e.X != test.x {
				t.Errorf("%s from %.17g z %.17g tick %d body %p want %p, at %.17g want %.17g", kind, test.from, test.z, test.steps, got, test.want, e.X, test.x)
			}
		}
	}
	near.X = -25
	s.entities.noteMobSection(near)
	near.X = -8.5
	s.entities.noteMobSection(near)
	shot := &Entity{Type: mustEntityType("snowball"), Dim: dimOverworld, X: -3, Y: 136.5, Z: -8.5}
	if got, _ := s.firstProjectileBody(shot, -11.5, 136.5, -8.5, false); got != tied {
		t.Fatal("tie after re-entry", got == near)
	}
}

func TestProjectileContactBeforeWall(t *testing.T) {
	for _, targetX := range []float64{7.5, 9.5} {
		s := simulationTestServer(t)
		d := s.dimensionByName(dimOverworld)
		d.w.SetBlock(world.Pos{X: 8, Y: 136, Z: 8}, mkBlockState(t, "obsidian", nil))
		target := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("villager"), Living: true, Health: 20, MaxHealth: 20, X: targetX, Y: 136, Z: 8.5, NoAI: true})
		shot := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("fireball"), X: 6.5, Y: 136.5, Z: 8.5, MotionX: 5})
		s.arrowTickStep()
		x, hp := 8., float32(20)
		if targetX < 8 {
			x, hp = 7.199999988079071, 14
		}
		if shot.X != x || target.Health != hp {
			t.Fatalf("target at %g hit at %.17g hp %g want %g %g", targetX, shot.X, target.Health, x, hp)
		}
	}
}

func TestOwnerlessProjectileBlastSource(t *testing.T) {
	for _, kind := range []string{"wither_skull", "fireball"} {
		shot := &Entity{Dim: dimOverworld, Type: mustEntityType(kind), ID: 73}
		damage := entityExplosion(shot).damage
		if damage.typeName != "explosion" || damage.cause != 0 || damage.direct != 73 {
			t.Fatal(kind, damage)
		}
	}
}
