//go:build blackbox

package blackbox

import (
	"slices"
	"testing"
)

func TestPatrolDataNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "PatrolKeeper", kind: "pillager", tag: "cold_patrol"}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon pillager 8.5 -59 9.5 {Tags:["cold_patrol"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,PatrolLeader:1b,Patrolling:1b,patrol_target:[I;-300,-60,128]}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -59, 9.5)
	}
	h.check = func(m map[string]any) {
		t.Helper()
		goal, _ := m["patrol_target"].([]int32)
		if m["PatrolLeader"] != int8(1) || m["Patrolling"] != int8(1) || !slices.Equal(goal, []int32{-300, -60, 128}) || m["drop_chances"] != nil {
			t.Fatalf("saved flags %v %v target %v chances %v", m["PatrolLeader"], m["Patrolling"], m["patrol_target"], m["drop_chances"])
		}
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		p.step(p.age(), 2)
		h.check(p.query(id, nil))
		t.Logf("%s pillager %d retained patrol data with AI disabled", phase, id)
	}
	h.run(t)
}
