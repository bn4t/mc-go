package server

import (
	"slices"
	"testing"
)

func TestFrozenMountedConversion(t *testing.T) {
	for _, kind := range []string{"piglin", "piglin_brute", "hoglin"} {
		t.Run(kind, func(t *testing.T) {
			s := New("unused")
			t.Cleanup(s.Stop)
			s.SetFrozen(true)
			spawn := func() *Entity {
				return s.entities.Spawn(&Entity{
					Type: mustEntityType(kind), Dim: dimOverworld, Living: true, NoGravity: true,
					X: .5, Y: 162, Z: .5, Health: 9, MaxHealth: 16, TimeInOverworld: 299,
					Effects: map[int32]mobEffectInst{0: {expiry: 500}},
				})
			}
			mount, free := spawn(), spawn()
			rider := frozenScalePlayer(t, s, "Seat", mount)
			sess := s.sessionByEntityID(rider.ID)
			if sess == nil {
				t.Fatal("rider session")
			}
			s.frozenMountedScaleCallbacksOwned()
			if mount.TimeInOverworld != 300 || free.TimeInOverworld != 299 || rider.Riding != mount.ID || sess.riding.Load() != mount.ID {
				t.Fatal("wrong clock at 300")
			}
			s.frozenMountedScaleCallbacksOwned()
			fresh, ok := s.entities.GetPtr(rider.Riding)
			if _, live := s.entities.GetPtr(mount.ID); live || !ok || fresh.ID == mount.ID || fresh.Type != mustEntityType(mobOverworldZombifies[kind].dst) || sess.riding.Load() != fresh.ID || !slices.Equal(fresh.Passengers, []int32{rider.ID}) || len(mount.Passengers) > 0 || rider.BoardingCooldown != 0 {
				t.Fatal("missing or stale seat after replacement")
			}
			if !slices.Equal(s.pendingSeatChanges[fresh.ID], []int32{rider.ID}) {
				t.Fatal("transfer would repeat the rider list to its owner")
			}
			sx, sy, sz := playerSeatPos(fresh, rider.ID, sess.collisionScale)
			x, y, z, _, _, _ := sess.Pos()
			if x != sx || y != sy || z != sz || x != rider.X || y != rider.Y || z != rider.Z {
				t.Fatalf("rider position %v %v %v want %v %v %v", x, y, z, sx, sy, sz)
			}
			check := func(n int32) {
				t.Helper()
				if fresh.TickCount != n || fresh.Effects[8].wireRemaining(s.clock.count) != 200-n || fresh.Effects[0].wireRemaining(s.clock.count) != 498-n || free.TimeInOverworld != 299 || free.TickCount != 0 {
					t.Fatalf("step %d age %d effects %v free age %d timer %d", n, fresh.TickCount, fresh.Effects, free.TickCount, free.TimeInOverworld)
				}
			}
			check(0)
			s.frozenMountedScaleCallbacksOwned()
			check(1)
			s.releaseSeat(sess)
			s.frozenMountedScaleCallbacksOwned()
			check(1)
		})
	}
}
