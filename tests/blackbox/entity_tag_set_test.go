//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestEntityTagSetParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "DragonMarks", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		m.command("gamemode creative @s")
		for i, kind := range []string{"zombie", "pig", "armor_stand", "oak_boat", "chest_minecart", "arrow", "end_crystal", "ender_dragon", "egg", "interaction", "wither", "falling_block", "snowball", "slime", "item", "experience_orb", "command_block_minecart", "cow"} {
			typ, ok := server.EntityTypeID(kind)
			if !ok {
				t.Fatal(kind)
			}
			cmd := fmt.Sprintf("summon %s %d.5 170 0.5 {Tags:['Flight','Keep','Flight'],NoAI:1b,NoGravity:1b,Silent:1b,Item:{id:'stone',count:3}}", kind, i%15)
			if err := m.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			var id int32
			waitNoteUsePacket(t, m.ctx, m.client, kind, func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySpawnEntity {
					return false
				}
				a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
				if !ok || a.typ != typ {
					return false
				}
				id = a.eid
				return true
			})
			target := "@e[type=" + kind + ",limit=1]"
			var identity string
			check := func(label string) {
				v := m.query(id, nil)
				if !m.witness("if entity " + target) {
					t.Fatalf("lost %s at %s", kind, label)
				}
				if label == "spawn" {
					identity = fmt.Sprint(v["UUID"])
				}
				if identity == "<nil>" || identity != fmt.Sprint(v["UUID"]) {
					t.Fatalf("%s changed target %v", label, v["UUID"])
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
					if m.witness("if entity @e[type=" + kind + ",tag=" + key + "]") {
						selected = append(selected, key)
					}
				}
				row := fmt.Sprintf("%s.%s %v %v", kind, label, values, selected)
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
			check("spawn")
			m.command("tag " + target + " remove Flight")
			check("remove")
			m.command("tag " + target + " add Next")
			check("add")
			m.command("data merge entity " + target + ` {Tags:["Reload","Reload"]}`)
			check("replace")
			m.command("data remove entity " + target + " Tags")
			check("clear")
		}
		checkHiveRows(t, "entity command tags", rows, "919ca5f93f28c4453b7531779a6c2b81ac07fee0fdbc9ec21745bfeb101e13db")
		reference = rows
	})
}
