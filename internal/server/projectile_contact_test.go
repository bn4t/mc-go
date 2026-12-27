package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestProjectileWallBeforeTarget(t *testing.T) {
	for _, closed := range []bool{false, true} {
		s := simulationTestServer(t)
		d := s.dimensionByName(dimOverworld)
		p := world.Pos{X: -9, Y: 136, Z: -8}
		open := "true"
		if closed {
			open = "false"
		}
		d.w.SetBlock(p, mkBlockState(t, "oak_fence_gate", map[string]string{"facing": "east", "open": open}))
		target := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Living: true, Health: 20, MaxHealth: 20, Dim: dimOverworld, X: -7.5, Y: 136, Z: -7.5, NoAI: true, Silent: true})
		shot := s.entities.Spawn(&Entity{Type: mustEntityType("small_fireball"), Dim: dimOverworld, X: -10.5, Y: 136.5, Z: -7.5, MotionX: 5})
		s.arrowTickStep()
		if _, ok := s.entities.Get(shot.ID); ok {
			t.Fatal("survived impact")
		}
		if closed {
			if shot.X != -8.625 || target.Health != 20 || target.FireTicks != 0 {
				t.Fatalf("closed gate hit at %g, target health %g fire %d", shot.X, target.Health, target.FireTicks)
			}
		} else if target.Health != 15 || target.FireTicks != 100 {
			t.Fatalf("open gate target health %g fire %d", target.Health, target.FireTicks)
		}
	}
}

func TestBottleImpactFaces(t *testing.T) {
	for face := pDown; face <= pEast; face++ {
		s := simulationTestServer(t)
		d := s.dimensionByName(dimOverworld)
		d.w.SetBlock(world.Pos{X: -9, Y: 136, Z: 8}, mkBlockState(t, "obsidian", nil))
		dx, dy, dz := face.step()
		nx, ny, nz := float64(dx), float64(dy), float64(dz)
		shot := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("experience_bottle"), NoGravity: true, X: -8.5 + nx*2, Y: 136.5 + ny*2, Z: 8.5 + nz*2, MotionX: -3 * nx, MotionY: -3 * ny, MotionZ: -3 * nz})
		s.arrowTickStep()
		if _, ok := s.entities.Get(shot.ID); ok {
			t.Fatal(face, "bottle survived")
		}
		var total int32
		for _, orb := range s.entities.All() {
			if orb.Type != mustEntityType("experience_orb") {
				continue
			}
			total += orb.OrbValue * orb.OrbCount
			if orb.X != -8.5+.75*nx || orb.Y != 136.5+.75*ny || orb.Z != 8.5+.75*nz || nx*orb.MotionX+ny*orb.MotionY+nz*orb.MotionZ < 0 {
				t.Fatalf("%v orb pos %g %g %g motion %g %g %g", face, orb.X, orb.Y, orb.Z, orb.MotionX, orb.MotionY, orb.MotionZ)
			}
		}
		if total < 3 || total > 11 {
			t.Fatal(face, "total XP", total)
		}
	}
}

func TestUntargetedBulletFlight(t *testing.T) {
	for _, flat := range []bool{false, true} {
		s := simulationTestServer(t)
		b := s.entities.Spawn(&Entity{Type: mustEntityType("shulker_bullet"), Dim: dimOverworld, NoGravity: flat, X: 3, Y: 148, Z: -5, MotionX: .5, MotionY: .25, MotionZ: -.25})
		y, v := 148., .25
		for i := 1; i <= 24; i++ {
			s.arrowTickStep()
			if !flat {
				v -= .04
			}
			y += v
			if b.X != 3+float64(i)*.5 || b.Z != -5-float64(i)*.25 || b.Y != y || b.MotionX != .5 || b.MotionY != v || b.MotionZ != -.25 {
				t.Fatalf("flat %t tick %d pos %g %g %g motion %g %g %g", flat, i, b.X, b.Y, b.Z, b.MotionX, b.MotionY, b.MotionZ)
			}
		}
	}
}
