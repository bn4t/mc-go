//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/internal/server"
)

// Feed a real vanilla camel, restart the saved world on Go, then load
// Go's saved copy on vanilla. Follow the animal by UUID across all three.
func TestAnimalLoveNativeHandoff(t *testing.T) {
	const name = "LoveHandoff"
	actor := coldMotionUUIDNBT(server.OfflineUUID(name))
	left := int32(600)
	h := mobHandoff{name: name, kind: "camel", tag: "cold_love_camel"}
	h.create = func(p *entityReachProbe) int32 {
		c := p.client
		holdBreedFood(t, c, "cactus")
		if err := c.Command(`summon camel 8.5 -60 9.5 {Tags:["cold_love_camel"],NoAI:1b,PersistenceRequired:1b}`); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, c, "camel", 8.5, -60, 9.5)
		interactEquine(t, c, id)
		return id
	}
	h.check = func(data map[string]any) {
		checkAnimalLove(t, data, left, actor)
	}
	// Admission can tick the animal. Bound the first frozen query by
	// the saved timer and count exact steps from that point.
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		start := p.age()
		first := p.query(id, nil)
		remaining, ok := first["InLove"].(int32)
		if !ok || remaining <= 5 || remaining > left {
			t.Fatalf("%s timer before steps %v, prior %d", phase, first["InLove"], left)
		}
		checkAnimalLove(t, first, remaining, actor)
		p.step(start, 5)
		left = remaining - 5
		t.Logf("%s camel %v, feeder %v, timer %d to %d in five ticks", phase, first["UUID"], actor, remaining, left)
	}
	h.run(t)
}
