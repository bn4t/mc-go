//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The owner is a nullable UUID. Changing the player replaces only that
// field, while removing it also clears the tame bit. The sit bit survives.
func TestTamableOwnerWireParity(t *testing.T) {
	runMobAirProbe(t, "ShellTame", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("difficulty normal")
		p.command("clear @s")
		first, second := []int32{1, 2, 3, 4}, []int32{5, 6, 7, 8}
		const one = "130d0100000001000000020000000300000004"
		const zero = "130d0100000000000000000000000000000000"
		const two = "130d0100000005000000060000000700000008"
		var window int32
		for i, tc := range []struct {
			kind, health string
			aquatic      bool
		}{
			{"nautilus", "41700000", true},
			{"zombie_nautilus", "41700000", true},
			{"wolf", "41000000", false},
			{"cat", "41200000", false},
			{"parrot", "40c00000", false},
		} {
			tag := fmt.Sprintf("shell%d", i)
			target := "@e[tag=" + tag + ",limit=1]"
			variant := ""
			if tc.kind == "parrot" {
				variant = ",Variant:0"
			}
			cmd := fmt.Sprintf("summon %s 10.5 -60 .5 {NoAI:1b,Silent:1b,NoGravity:1b,Tags:[%q],Owner:[I;1,2,3,4]%s}", tc.kind, tag, variant)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, tc.kind, 10.5, -60, .5)
			var meta []string
			watch := func(q conformance.Packet) {
				if q.ID != server.IDPlayEntityMetadata {
					return
				}
				r := protocol.NewPacketReader(q.Data)
				x, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if x == id {
					meta = append(meta, fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():]))
				}
			}
			attach := "0408010508010903" + tc.health + "0f0001120004" + one + "ff"
			for j, step := range []struct {
				edit   string
				owner  []int32
				sit    int8
				frames []string
			}{
				{"", first, 0, []string{attach, attach}},
				{"merge entity " + target + " {Sitting:1b}", first, 1, []string{"120005ff"}},
				{"merge entity " + target + " {Owner:[I;5,6,7,8]}", second, 1, []string{two + "ff"}},
				{"remove entity " + target + " Owner", nil, 1, []string{"120001130d00ff"}},
				{"remove entity " + target + " Sitting", nil, 0, []string{"120000ff"}},
				{"merge entity " + target + " {Owner:[I;0,0,0,0]}", []int32{0, 0, 0, 0}, 0, []string{"120004" + zero + "ff"}},
				{"remove entity " + target + " Owner", nil, 0, []string{"120000130d00ff"}},
				{"merge entity " + target + " {Owner:[I;5,6,7,8]}", second, 0, []string{"120004" + two + "ff"}},
			} {
				marker := fmt.Sprintf("%s-%d", tc.kind, j)
				if step.edit != "" {
					notePowerCommand(t, p.ctx, c, "data "+step.edit, "commands.data.entity.modified", marker+"Edit", watch)
				}
				// Fence the edit before stepping. The tracker also runs during freeze.
				d := p.query(id, watch)
				p.stepWatching(2, watch)
				d2 := p.query(id, watch)
				for _, state := range []map[string]any{d, d2} {
					owner, present := state["Owner"]
					if present != (step.owner != nil) || present && !reflect.DeepEqual(owner, step.owner) || state["Sitting"] != step.sit {
						t.Fatalf("%s Owner=%#v Sitting=%#v want %#v, %d", marker, owner, state["Sitting"], step.owner, step.sit)
					}
				}
				if !slices.Equal(meta, step.frames) {
					t.Fatalf("%s metadata %v, want %v", marker, meta, step.frames)
				}
				meta = nil
				if tc.aquatic {
					var want int32
					if step.owner != nil {
						window++
						want = window
					}
					packCells{}.open(p.entityReachProbe, id, want, 0, false, marker)
					if want != 0 {
						closePlacedBookMenu(t, c, want)
					}
				}
			}
			p.command("tp " + target + " 30.5 -60 20.5")
		}
	})
}

// Reopen the same animal on each server. Transfer ownership and replace
// its armor on Go, then verify the typed record and menu on vanilla.
func TestNautilusNativeHandoff(t *testing.T) {
	for _, kind := range []string{"nautilus", "zombie_nautilus"} {
		t.Run(kind, func(t *testing.T) {
			const tag = "cold_nautilus"
			owner := []int32{1, 2, 3, 4}
			sit := int8(1)
			cells := packCells{0: {"saddle", 1, 0}, 1: {"iron_nautilus_armor", 1, 0}}
			h := mobHandoff{name: "ShellHandoff", kind: kind, tag: tag}
			h.check = func(d map[string]any) {
				cells.checkGear(t, d)
				if !reflect.DeepEqual(d["Owner"], owner) || d["Sitting"] != sit {
					t.Fatalf("Owner=%#v Sitting=%#v, want %v %d", d["Owner"], d["Sitting"], owner, sit)
				}
			}
			checkMenu := func(p *entityReachProbe, id, window int32, marker string) {
				h.check(cells.open(p, id, window, 0, false, marker))
				closePlacedBookMenu(t, p.client, window)
			}
			h.create = func(p *entityReachProbe) int32 {
				p.command("gamemode survival")
				p.command("clear @s")
				if err := p.client.Command("summon " + kind + ` 8.5 -60 9.5 {Tags:["cold_nautilus"],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b,Owner:[I;1,2,3,4],Sitting:1b,equipment:{saddle:{id:"minecraft:saddle",count:1},body:{id:"minecraft:iron_nautilus_armor",count:1}}}`); err != nil {
					t.Fatal(err)
				}
				id := waitEntityAtBB(t, p.client, kind, 8.5, -60, 9.5)
				checkMenu(p, id, 1, "shellCreate")
				return id
			}
			h.resume = func(p *entityReachProbe, id int32, phase string) {
				checkMenu(p, id, 1, "shellCold"+phase)
				if phase == "Go" {
					p.command(`data merge entity @e[tag=cold_nautilus,limit=1] {Owner:[I;5,6,7,8],Sitting:0b,equipment:{body:{id:"minecraft:diamond_nautilus_armor",count:1}}}`)
					owner = []int32{5, 6, 7, 8}
					sit = 0
					cells[1] = packStack{"diamond_nautilus_armor", 1, 0}
					checkMenu(p, id, 2, "shellChanged")
				}
			}
			h.run(t)
		})
	}
}
