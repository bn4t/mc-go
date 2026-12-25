//go:build blackbox

package blackbox

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestPiglinInventoryNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "StashKeeper", kind: "piglin", tag: "cold_storage"}
	h.create = func(p *entityReachProbe) int32 {
		err := p.client.Command(`summon piglin 8.5 -59 9.5 {Tags:["cold_storage"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,CanPickUpLoot:1b,IsImmuneToZombification:1b,CannotHunt:1b,Inventory:[{id:"minecraft:gold_nugget",count:63},{id:"minecraft:gold_nugget",count:4},{id:"minecraft:stone",count:2,components:{"minecraft:repair_cost":7}},{id:"minecraft:stone",count:4},{id:"minecraft:emerald",count:2},{id:"minecraft:diamond",count:3},{id:"minecraft:iron_boots",count:2},{id:"minecraft:leather",count:6},{id:"minecraft:gold_ingot",count:2}]}`)
		if err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -59, 9.5)
	}
	h.check = func(m map[string]any) {
		t.Helper()
		it := func(id string, n int32) map[string]any { return map[string]any{"id": "minecraft:" + id, "count": n} }
		want := nbt.List{Elem: nbt.TagCompound, Items: []any{
			it("gold_nugget", 64), it("gold_nugget", 3),
			map[string]any{"id": "minecraft:stone", "count": int32(2), "components": map[string]any{"minecraft:repair_cost": int32(7)}},
			it("stone", 4), it("emerald", 2), it("diamond", 3), it("iron_boots", 1), it("leather", 6),
		}}
		if m["CannotHunt"] != int8(1) || !reflect.DeepEqual(m["Inventory"], want) {
			t.Fatalf("CannotHunt %#v inventory %#v, want eight occupied slots %#v", m["CannotHunt"], m["Inventory"], want)
		}
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		p.step(p.age(), 6)
		h.check(p.query(id, nil))
		t.Logf("%s piglin %d kept eight occupied slots through six steps", phase, id)
	}
	h.run(t)
}
