//go:build blackbox

package blackbox

import "testing"

func TestStrayTimerNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "FrostKeeper", kind: "skeleton", tag: "cold_clock"}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon skeleton 8.5 -59 9.5 {Tags:["cold_clock"],NoAI:1b,NoGravity:1b,Invulnerable:1b,PersistenceRequired:1b,StrayConversionTime:27}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -59, 9.5)
	}
	h.check = func(m map[string]any) {
		t.Helper()
		if m["StrayConversionTime"] != int32(27) || m["NoAI"] != int8(1) {
			t.Fatalf("saved skeleton time %#v NoAI %#v", m["StrayConversionTime"], m["NoAI"])
		}
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		p.step(p.age(), 6)
		h.check(p.query(id, nil))
		t.Logf("%s skeleton %d held the same armed timer through six dry steps with AI disabled", phase, id)
	}
	h.run(t)
}
