//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/nbt"
)

func TestDragonSummonTagsParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "DragonMarks", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		m.command("gamemode creative @s")
		id := m.spawnAt("ender_dragon", 5.5, 170, `["Flight","Keep","Flight"]`)
		const dragon = "@e[type=ender_dragon,limit=1]"
		var identity string
		check := func(label string) {
			v := m.query(id, nil)
			if !m.witness("if entity " + dragon) {
				t.Fatalf("lost dragon %s", label)
			}
			if label == "spawn" {
				identity = fmt.Sprint(v["UUID"])
			}
			if identity == "<nil>" || identity != fmt.Sprint(v["UUID"]) {
				t.Fatalf("%s changed dragon %v", label, v["UUID"])
			}
			var values []string
			if v["Tags"] != nil {
				l, ok := v["Tags"].(nbt.List)
				if !ok || l.Elem != nbt.TagString {
					t.Fatalf("%s malformed %v", label, v["Tags"])
				}
				for _, tag := range l.Items {
					values = append(values, tag.(string))
				}
			}
			slices.Sort(values)
			var selected []string
			for _, key := range []string{"Flight", "Keep", "Next", "Reload"} {
				if m.witness("if entity @e[type=ender_dragon,tag=" + key + "]") {
					selected = append(selected, key)
				}
			}
			row := fmt.Sprintf("%s %v %v %v %v %v", label, values, selected, v["NoGravity"], v["Silent"], v["NoAI"])
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
		}
		check("spawn")
		m.command("tag " + dragon + " remove Flight")
		check("remove")
		m.command("tag " + dragon + " add Next")
		check("add")
		m.command("data merge entity " + dragon + ` {Tags:["Reload","Reload"]}`)
		check("replace")
		m.command("data remove entity " + dragon + " Tags")
		check("clear")
		checkHiveRows(t, "dragon tags", rows, "f3b0778520275e8f5ed914d776006f8516318d9e694dfccd5a6c2bb3b19461dd")
		reference = rows
	})
}
