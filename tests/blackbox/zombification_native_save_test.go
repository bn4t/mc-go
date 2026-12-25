//go:build blackbox

package blackbox

import "testing"

func TestZombificationNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "GoldKeeper", kind: "piglin", tag: "cold_immunity"}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon piglin 8.5 -59 9.5 {Tags:["cold_immunity"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,CanPickUpLoot:1b,IsImmuneToZombification:1b,TimeInOverworld:296}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -59, 9.5)
	}
	h.check = func(m map[string]any) {
		t.Helper()
		if m["IsImmuneToZombification"] != int8(1) || m["TimeInOverworld"] != int32(296) || m["NoAI"] != int8(1) {
			t.Fatalf("saved piglin immunity %#v time %#v NoAI %#v", m["IsImmuneToZombification"], m["TimeInOverworld"], m["NoAI"])
		}
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		p.step(p.age(), 6)
		h.check(p.query(id, nil))
		t.Logf("%s piglin %d kept its saved immunity and counter through six disabled AI steps", phase, id)
	}
	h.run(t)
}
