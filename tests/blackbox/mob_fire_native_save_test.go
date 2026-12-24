//go:build blackbox

package blackbox

import "testing"

// The animal can tick during a cold join. Its age supplies the number of
// admitted living frames independently of the two short countdowns. Keep it
// damage-proof across both handoffs so no hit can restart the hurt timer.
// Use a cow so passive equine healing cannot mask the first real hit.
func TestMobFireNativeHandoff(t *testing.T) {
	const target = "@e[tag=cold_burn,limit=1]"
	h := mobHandoff{name: "BurnHandoff", kind: "cow", tag: "cold_burn"}
	var elapsed int32
	var hit bool
	h.check = func(data map[string]any) {
		t.Helper()
		hp, hurt := float32(10), int16(2000-elapsed)
		if hit {
			hp, hurt = 9, 9
		}
		if data["Age"] != int32(7000-elapsed) || data["Fire"] != int16(4000-elapsed) || data["HurtTime"] != hurt || data["Health"] != hp {
			t.Fatalf("after %d frames: age/fire/hurt/health %v %v %v %v, want %d %d %d %g", elapsed, data["Age"], data["Fire"], data["HurtTime"], data["Health"], 7000-elapsed, 4000-elapsed, hurt, hp)
		}
	}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon cow 8.5 -60 9.5 {Tags:["cold_burn"],NoAI:1b,Silent:1b,PersistenceRequired:1b,Invulnerable:1b,Age:7000,Fire:4000s,HurtTime:2000s}`); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, p.client, "cow", 8.5, -60, 9.5)
		h.check(p.query(id, nil))
		p.step(p.age(), 3)
		elapsed = 3
		return id
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		row := p.query(id, nil)
		age, ok := row["Age"].(int32)
		if !ok || age > 7000-elapsed || age < 6000 {
			t.Fatalf("%s admission Age=%v after %d frames", phase, row["Age"], elapsed)
		}
		elapsed = 7000 - age
		t.Logf("%s UUID %v after %d frames, fire %v hurt %v", phase, row["UUID"], elapsed, row["Fire"], row["HurtTime"])
		h.check(row)
		p.step(p.age(), 5)
		elapsed += 5
		h.check(p.query(id, nil))
		if phase == "vanilla" {
			// Clear only invulnerability. The restored counter determines the
			// first damaging frame, including the boundary just before the hit.
			p.command("data merge entity " + target + " {Invulnerable:0b}")
			if n := (4000 - elapsed) % 20; n != 0 {
				p.step(p.age(), int(n))
				elapsed += n
			}
			h.check(p.query(id, nil))
			p.step(p.age(), 1)
			elapsed++
			hit = true
		}
	}
	h.run(t)
}
