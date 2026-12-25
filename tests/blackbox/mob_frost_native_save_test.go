//go:build blackbox

package blackbox

import "testing"

// Calibrate the two-tick thaw from a separate age countdown. Both
// servers can admit the cow before the cold player's freeze command.
func TestMobFrostNativeHandoff(t *testing.T) {
	const sel = "@e[tag=cold_frost,limit=1]"
	h := mobHandoff{name: "FrostSave", kind: "cow", tag: "cold_frost"}
	var elapsed int32
	frozen := int32(5000)
	h.check = func(row map[string]any) {
		t.Helper()
		if row["Age"] != int32(7000-elapsed) || row["TicksFrozen"] != frozen || row["Health"] != float32(10) || row["NoAI"] != int8(1) || row["Invulnerable"] != int8(1) {
			t.Fatalf("after %d frames age=%v freeze=%v (want %d) HP=%v NoAI=%v invulnerable=%v", elapsed, row["Age"], row["TicksFrozen"], frozen, row["Health"], row["NoAI"], row["Invulnerable"])
		}
	}
	step := func(p *entityReachProbe, n int32) {
		p.step(p.age(), int(n))
		elapsed += n
		frozen -= 2 * n
	}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon cow 8.5 -60 9.5 {Tags:["cold_frost"],NoAI:1b,Invulnerable:1b,PersistenceRequired:1b,Age:7000,TicksFrozen:5000}`); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, p.client, "cow", 8.5, -60, 9.5)
		h.check(p.query(id, nil))
		step(p, 3)
		return id
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		row := p.query(id, nil)
		age, ok := row["Age"].(int32)
		if !ok || age > 7000-elapsed || age < 6000 {
			t.Fatalf("%s admission age %v after %d frames", phase, row["Age"], elapsed)
		}
		admitted := 7000 - age - elapsed
		elapsed += admitted
		frozen -= 2 * admitted
		h.check(row)
		t.Logf("%s admitted %d frames and recovered %d freeze ticks for %v", phase, admitted, frozen, row["UUID"])
		if phase == "Go" {
			movingBorderReply(t, p.command("data merge entity "+sel+" {TicksFrozen:3601}"), "commands.data.entity.modified")
			frozen = 3601
			h.check(p.query(id, nil))
		}
		step(p, 6)
		h.check(p.query(id, nil))
	}
	h.run(t)
}
