//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/internal/nbt"
)

// Verify the same UUID in live replies and on disk across a vanilla
// save, a Go restart and save, and a second vanilla load.
func TestSulfurCubeNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "CubeKeeper", kind: "sulfur_cube", tag: "cold_cube"}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon sulfur_cube 8.5 -57 9.5 {Tags:["cold_cube"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,Age:-1200,AgeLocked:1b,ForcedAge:43,Size:3,Health:3.5f,pickup_timer:7,fuse:-3,from_bucket:1b,equipment:{body:{id:"minecraft:stone",count:1}}}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -57, 9.5)
	}
	h.check = func(d map[string]any) {
		t.Helper()
		for key, want := range map[string]any{"Size": int32(3), "Health": float32(3.5), "Age": int32(-1200), "AgeLocked": int8(1), "ForcedAge": int32(43), "wasOnGround": int8(0), "pickup_timer": int32(7), "fuse": int32(-3), "from_bucket": int8(1), "CanPickUpLoot": int8(0)} {
			if got := d[key]; got != want {
				t.Fatalf("cube %v %s = %v (%T), want %v (%T)", d["UUID"], key, got, got, want, want)
			}
		}
		gear, _ := d["equipment"].(map[string]any)
		body, _ := gear["body"].(map[string]any)
		if body["id"] != "minecraft:stone" || body["count"] != int32(1) || d["FromBucket"] != nil {
			t.Fatalf("cube %v body=%v old bucket flag=%v", d["UUID"], body, d["FromBucket"])
		}
		attrs, _ := d["attributes"].(nbt.List)
		for id, want := range map[string]float64{"minecraft:max_health": 16, "minecraft:movement_speed": float64(float32(.6))} {
			matches := 0
			for _, v := range attrs.Items {
				row, _ := v.(map[string]any)
				if row["id"] == id {
					matches++
					if row["base"] != want {
						t.Fatalf("%s on disk or live = %v, want %.15g", id, row["base"], want)
					}
				}
			}
			if matches != 1 {
				t.Fatalf("expected one %s, got %v", id, attrs.Items)
			}
		}
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		start := p.age()
		h.check(p.query(id, nil))
		p.step(start, 3)
		t.Logf("%s locked cube %d stepped three ticks from %d", phase, id, start)
	}
	h.run(t)
}
