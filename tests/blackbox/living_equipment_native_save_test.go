//go:build blackbox

package blackbox

import (
	"reflect"
	"testing"
)

func TestLivingEquipmentNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "GearKeeper", kind: "piglin", tag: "cold_gear"}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon piglin 8.5 -59 9.5 {Tags:["cold_gear"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,CanPickUpLoot:1b,IsImmuneToZombification:1b,equipment:{mainhand:{id:"minecraft:iron_sword",count:1,components:{"minecraft:damage":6}},offhand:{id:"minecraft:gold_ingot",count:1}},drop_chances:{offhand:2f}}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -59, 9.5)
	}
	h.check = func(m map[string]any) {
		t.Helper()
		want := map[string]any{
			"mainhand": map[string]any{"id": "minecraft:iron_sword", "count": int32(1), "components": map[string]any{"minecraft:damage": int32(6)}},
			"offhand":  map[string]any{"id": "minecraft:gold_ingot", "count": int32(1)},
		}
		if !reflect.DeepEqual(m["equipment"], want) || !reflect.DeepEqual(m["drop_chances"], map[string]any{"offhand": float32(2)}) || m["IsImmuneToZombification"] != int8(1) {
			t.Fatalf("piglin equipment %#v, chances %#v, immunity %#v", m["equipment"], m["drop_chances"], m["IsImmuneToZombification"])
		}
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		p.step(p.age(), 2)
		h.check(p.query(id, nil))
		t.Logf("%s piglin %d kept both held items, damage and offhand drop chance", phase, id)
	}
	h.run(t)
}
