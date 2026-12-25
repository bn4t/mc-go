package server

import (
	"math"
	"slices"
	"testing"

	"mc-go/internal/world"
)

func TestPatrolRouteBounds(t *testing.T) {
	start, goal := world.Pos{}, world.Pos{X: 4}
	free := func(world.Pos) bool { return true }
	if got := patrolRoute(start, goal, 4, free); !slices.Equal(got, []world.Pos{{X: 1}, {X: 2}, {X: 3}}) {
		t.Fatalf("cardinal route %v", got)
	}
	if got := patrolRoute(start, goal, 3, free); len(got) > 0 {
		t.Fatalf("travel beyond range %v", got)
	}
	// A diagonal opening alone must not allow a passage across two
	// blocked cardinal neighbors.
	corner := func(p world.Pos) bool { return p.X > 0 && p.Z > 0 }
	if got := patrolRoute(start, world.Pos{X: 2, Z: 2}, 16, corner); len(got) > 0 {
		t.Fatalf("cut blocked corner %v", got)
	}
	clear := func(p world.Pos) bool { return p.X != 2 || p.Z == 1 }
	got := patrolRoute(start, goal, 16, clear)
	if !slices.Contains(got, world.Pos{X: 2, Z: 1}) || patrolGridDistance(goal, got[len(got)-1]) > 1 {
		t.Fatalf("missed opening %v", got)
	}
}

func TestPatrolDriveFrames(t *testing.T) {
	s := nativeSaveTestServer(t)
	d := s.dims[dimOverworld]
	for x := -1; x <= 35; x++ {
		for z := -1; z <= 15; z++ {
			d.w.SetBlock(world.Pos{X: x, Y: 1, Z: z}, world.Stone)
		}
	}
	// The selector's phase is a function of the entity ID.
	s.entities.nextID.Store(2)
	add := func(x, z float64, leader bool) *Entity {
		return s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("pillager"), Living: true, X: x, Y: 2, Z: z, Grounded: true, Patrolling: true, PatrolLeader: leader, PatrolTarget: world.Pos{X: 300, Y: 2}, HasPatrolTarget: true})
	}
	a, b := add(4.5, .5, true), add(.5, 4.5, false)
	mobs := []*Entity{b, a}
	orderPatrolMembers(mobs)
	if mobs[0] != a {
		t.Fatal("leader must move before this companion")
	}
	want := world.Pos{X: 14, Y: 2, Z: 3}
	for frame := 1; frame <= 220; frame++ {
		s.clock.count++
		for _, e := range mobs {
			e.TickCount++
			if !s.mobPatrolStep(e, d, d.w) {
				t.Fatalf("inactive at tick %d", frame)
			}
		}
		switch frame {
		case 102:
			want = world.Pos{X: 22, Y: 2, Z: 6}
		case 198:
			want = world.Pos{X: 30, Y: 2, Z: 8}
		}
		if b.PatrolTarget != want {
			t.Fatalf("tick %d target %v want %v", frame, b.PatrolTarget, want)
		}
	}
	if math.Abs(a.X-23.260614633535848) > 1e-12 || math.Abs(a.Z-6.474670714403811) > 1e-12 {
		t.Fatalf("leader drifted to %.17g,%.17g", a.X, a.Z)
	}
	if len(a.patrolPath) == 0 {
		t.Fatal("expected a walk still in progress")
	}
	loadPatrolFields(a, byte(1), byte(1), nil)
	if a.patrolPath != nil || s.mobPatrolStep(a, d, d.w) {
		t.Fatal("kept walking with no target")
	}
}

func TestPatrolCompanionRange(t *testing.T) {
	s := nativeSaveTestServer(t)
	leader := s.entities.Spawn(&Entity{Type: mustEntityType("pillager"), Dim: dimOverworld})
	follower := s.entities.Spawn(&Entity{Type: leader.Type, Dim: leader.Dim, X: 16.59})
	if party := s.patrolCompanions(leader); len(party) != 1 || party[0] != follower {
		t.Fatal("ignored overlap at outer edge")
	}
	follower.X = 16.61
	if party := s.patrolCompanions(leader); len(party) != 0 {
		t.Fatal("included disjoint box")
	}
}
