package server

import (
	"mc-go/internal/nbt"
	"mc-go/internal/world"
	"testing"
)

func TestPatrolFieldTypes(t *testing.T) {
	var e Entity
	for _, v := range []any{
		[]byte{0xfd, 0, 3},
		[]int32{-3, 0, 3, 99},
		[]int64{4294967293, 0, 3},
		nbt.List{Items: []any{float64(-3.9), 0.25, 3.1}},
	} {
		loadPatrolFields(&e, int32(256), -.1, v)
		if !e.Patrolling || e.PatrolLeader || !e.HasPatrolTarget || e.PatrolTarget != (world.Pos{X: -3, Z: 3}) {
			t.Fatalf("lost numeric target %v active=%v leader=%v goal=%v", v, e.Patrolling, e.PatrolLeader, e.PatrolTarget)
		}
		loadPatrolFields(&e, int8(-1), nil, nil)
		if e.Patrolling || !e.PatrolLeader || e.HasPatrolTarget || e.PatrolTarget != (world.Pos{}) || e.DropChances != nil {
			t.Fatal("removal retained state or armed banner drop")
		}
	}
	for _, v := range []any{nil, []byte{1}, []int64{1, 2}, []int32{}, nbt.List{Items: []any{"1", "2", "3"}}, nbt.List{Items: []any{int32(1), int32(2)}}, int32(0)} {
		if _, ok := patrolBlockPos(v); ok {
			t.Fatalf("accepted malformed target %v", v)
		}
	}
}

func TestPatrolPassengerReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"pig", "1", "2", "1", `{NoAI:1b,NoGravity:1b,Passengers:[{id:"minecraft:pillager",NoAI:1b,PatrolLeader:1b,Patrolling:1b,patrol_target:[I;-27,3,5]}]}`})
	check := func(s *Server) {
		t.Helper()
		count := 0
		for _, m := range s.entities.All() {
			if m.Type != mustEntityType("pillager") {
				continue
			}
			count++
			if !m.Patrolling || !m.PatrolLeader || m.Riding == 0 || !m.HasPatrolTarget || m.PatrolTarget != (world.Pos{X: -27, Y: 3, Z: 5}) {
				t.Fatalf("rider %d mount %d active=%v leader=%v goal=%v", m.ID, m.Riding, m.Patrolling, m.PatrolLeader, m.PatrolTarget)
			}
			for _, key := range []string{"Patrolling", "PatrolLeader", "patrol_target"} {
				if _, found := m.ExtraNBT[key]; found {
					t.Fatalf("untyped %s", key)
				}
			}
		}
		if count != 1 {
			t.Fatalf("got %d pillagers", count)
		}
	}
	check(s)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	other := nativeSaveTestServer(t)
	other.WorldDir = s.WorldDir
	if err := other.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	check(other)
}
