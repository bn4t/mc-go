//go:build blackbox

package blackbox

import (
	"maps"
	"testing"
)

func TestEquipmentDropChanceNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "DropKeeper", kind: "pig", tag: "cold_chances"}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon pig 8.5 -59 9.5 {Tags:["cold_chances"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,drop_chances:{mainhand:2f,head:0.25f,feet:0f,chest:0.085f}}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -59, 9.5)
	}
	h.check = func(m map[string]any) {
		t.Helper()
		got, _ := m["drop_chances"].(map[string]any)
		if !maps.Equal(got, map[string]any{"mainhand": float32(2), "head": float32(.25), "feet": float32(0)}) {
			t.Fatalf("%s saved drop chances %+v", h.kind, got)
		}
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		p.step(p.age(), 2)
		t.Logf("%s retained equipment chances for %d", phase, id)
	}
	h.run(t)
}
