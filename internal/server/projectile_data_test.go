package server

import "testing"

func TestProjectileOwnerRebind(t *testing.T) {
	s := simulationTestServer(t)
	words := []int32{-2, 4, 15, 44}
	uid := uuidFromInts(words)
	for _, kind := range []string{"snowball", "egg", "ender_pearl", "experience_bottle", "splash_potion", "lingering_potion", "llama_spit", "small_fireball", "fireball", "wither_skull", "dragon_fireball", "shulker_bullet", "arrow", "spectral_arrow", "trident"} {
		if !usesProjectileFlight(kind) {
			t.Fatal("missing load", kind)
		}
		shot := s.entities.Spawn(&Entity{Type: mustEntityType(kind), Dim: dimOverworld})
		s.loadProjectileFlight(shot, map[string]any{"Owner": words, "dangerous": int32(257), "LeftOwner": -0.1, "HasBeenShot": int32(256)})
		check := func(id int32, live *Entity) {
			t.Helper()
			s.resolveProjectileOwner(shot)
			p, m := s.livingProjectileOwner(shot)
			if p != nil || m != live || !shot.HasProjOwner || shot.ProjOwner != uid || shot.arrowShooter != id || shot.Data != id || shot.Dangerous != (kind == "wither_skull") || !shot.LeftOwner || shot.HasBeenShot {
				t.Fatalf("%s id=%d data=%d living=%t dangerous=%t flags=%t/%t", kind, shot.arrowShooter, shot.Data, m != nil, shot.Dangerous, shot.LeftOwner, shot.HasBeenShot)
			}
		}
		check(0, nil)
		cart := s.entities.Spawn(&Entity{Type: mustEntityType("minecart"), Dim: dimOverworld})
		cart.UUID = uid
		check(cart.ID, nil)
		s.entities.Remove(cart.ID)
		check(0, nil)
		mob := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Dim: dimOverworld, Living: true})
		mob.UUID = uid
		check(mob.ID, mob)
		s.loadProjectileFlight(shot, nil)
		if shot.Dangerous || shot.HasProjOwner || shot.arrowShooter != 0 || shot.Data != 0 || shot.LeftOwner || shot.HasBeenShot {
			t.Fatal("reload", kind)
		}
		s.entities.Remove(shot.ID)
		s.entities.Remove(mob.ID)
	}
}

func TestNaturalShotOwner(t *testing.T) {
	s := simulationTestServer(t)
	llama := s.entities.Spawn(&Entity{Type: mustEntityType("llama"), Living: true, Dim: dimOverworld, X: -10.5, Y: 141, Z: -7.5, Silent: true})
	s.llamaSpitLaunch(llama, 2.5, 141, -7.5, 2)
	var shot *Entity
	for _, e := range s.entities.Live() {
		if e.Type == mustEntityType("llama_spit") {
			shot = e
		}
	}
	if shot == nil || !shot.HasProjOwner || shot.ProjOwner != llama.UUID || shot.Data != llama.ID || !shot.deferSpitFlight {
		t.Fatal("launch")
	}
	x := shot.X
	s.arrowTickStep()
	if shot.X != x || shot.deferSpitFlight || shot.TicksLived != 0 {
		t.Fatal("moved on launch")
	}
	s.arrowTickStep()
	if shot.X <= x || shot.TicksLived != 1 {
		t.Fatal("did not move")
	}
	for _, kind := range []string{"small_fireball", "fireball"} {
		fb := s.spawnMobFireball(llama, kind, 1, 141, 1, 1, 0, 0, 1)
		if !fb.HasProjOwner || fb.ProjOwner != llama.UUID || fb.arrowShooter != llama.ID || fb.Data != llama.ID {
			t.Fatal(kind)
		}
	}
}

func TestSkullShooterHealthCap(t *testing.T) {
	s := simulationTestServer(t)
	mob := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Living: true, Health: 18, MaxHealth: 20, Dim: dimOverworld, X: 1, Y: 141, Z: 7, Silent: true})
	target := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Living: true, Health: 6, MaxHealth: 20, Dim: dimOverworld, X: 5, Y: 141, Z: 1, Silent: true})
	shot := s.entities.Spawn(&Entity{Type: mustEntityType("wither_skull"), Dim: dimOverworld, X: 2, Y: 141.5, Z: 1, MotionX: 5})
	s.loadProjectileFlight(shot, map[string]any{"Owner": uuidInts(mob.UUID)})
	s.arrowTickStep()
	if !target.Dying || mob.Health != 20 {
		t.Fatalf("victim=%g owner=%g", target.Health, mob.Health)
	}
}
