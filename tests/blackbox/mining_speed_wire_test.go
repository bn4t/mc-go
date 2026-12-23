//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/world"
)

// The first observer crack stage exposes the progress of the start
// action independently of how many player frames run before the ack.
func TestMiningSpeedWireParity(t *testing.T) {
	const player, watcher = "SpeedMiner", "SpeedView"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(player, watcher)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			m := openMiningProbe(t, host.addr, player, watcher)
			d := m.movingBorderDriver
			age := m.age()
			attr := func(name, value string) {
				t.Helper()
				movingBorderReply(t, d.command("attribute @s minecraft:"+name+" base set "+value), "commands.attribute.base_value.set.success")
			}
			effect := func(name string, amp int) {
				t.Helper()
				movingBorderReply(t, d.command(fmt.Sprintf("effect give @s minecraft:%s infinite %d true", name, amp)), "commands.effect.give.success.single")
			}
			clear := func() {
				t.Helper()
				movingBorderReply(t, d.command("effect clear @s"), "commands.effect.clear.everything.success.single")
			}
			check := func(label string, stage int) {
				t.Helper()
				m.install(3)
				m.action(0)
				waitNoteUsePacket(t, m.ctx, m.view, label, func(p conformance.Packet) bool {
					m.observe(p)
					return len(m.stages) > 0 || len(m.changes) > 0
				})
				first := -1
				if len(m.stages) > 0 {
					first = int(m.stages[0])
					m.action(1)
				}
				block := "dirt"
				if first < 0 {
					block = "air"
				}
				m.state(label, block)
				if first != stage {
					t.Errorf("%s first stage %d, want %d (-1 for instant)", label, first, stage)
				}
				if first < 0 {
					if !slices.Equal(m.changes, []world.Block{world.Air}) || len(m.stages) != 0 {
						t.Errorf("%s instant break %v %v", label, m.changes, m.stages)
					}
				} else if len(m.changes) != 0 || m.stages[len(m.stages)-1] != 0xff {
					t.Errorf("%s cancel %v %v", label, m.changes, m.stages)
				}
			}
			check("bare hand", 0)
			attr("block_break_speed", "0")
			check("zero speed", 0)
			if !slices.Equal(m.stages, []byte{0, 0xff}) {
				t.Errorf("zero speed advanced before cancellation: %v", m.stages)
			}
			attr("block_break_speed", "7.5")
			check("half progress", 5)
			effect("haste", 0)
			check("haste I", 6)
			effect("conduit_power", 2)
			check("stronger conduit", 8)
			effect("mining_fatigue", 0)
			check("combined fatigue I", 2)
			clear()
			attr("block_break_speed", "100")
			effect("mining_fatigue", 1)
			check("fatigue II", 6)
			clear()
			attr("block_break_speed", "1024")
			effect("mining_fatigue", 2)
			check("fatigue III", 1)
			clear()
			effect("mining_fatigue", 3)
			check("fatigue IV", 0)
			clear()
			attr("block_break_speed", "14.99999")
			check("below instant", 9)
			attr("block_break_speed", "15")
			check("instant", -1)
			attr("block_break_speed", "1")
			attr("mining_efficiency", "2")
			check("efficiency without tool", 0)
			for i, tool := range []string{"stone_shovel", "stone_shovel[enchantments={efficiency:2}]"} {
				if err := m.client.Command("item replace entity @s weapon.mainhand with minecraft:" + tool); err != nil {
					t.Fatal(err)
				}
				waitNoteUsePacket(t, m.ctx, m.client, tool, func(p conformance.Packet) bool {
					st, _, ok := openBookHeldSlot(t, p, 0)
					if !ok || st.ID != world.ItemIDs["stone_shovel"] || st.Count != 1 {
						return false
					}
					if st.Ench != []string{"", "8:2"}[i] {
						t.Fatalf("%s enchantments %q", tool, st.Ench)
					}
					return true
				})
				check(tool, []int{4, 7}[i])
			}
			// The efficiency modifier scales the attribute and enchantment
			// together. The break-speed modifier scales the entire result.
			movingBorderReply(t, d.command("attribute @s minecraft:mining_efficiency modifier add test:half -0.5 add_multiplied_total"), "commands.attribute.modifier.add.success")
			check("half efficiency", 5)
			movingBorderReply(t, d.command("attribute @s minecraft:block_break_speed modifier add test:double 1 add_multiplied_total"), "commands.attribute.modifier.add.success")
			check("double speed", -1)
			d.expectAge(age)
		})
	}
}
