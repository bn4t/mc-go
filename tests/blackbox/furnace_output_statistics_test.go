//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestFurnaceResultStatisticsParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "AwardTake", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		enableInventoryClock(m)
		m.command("gamemode survival")
		var rows []string
		for i, tc := range []struct {
			label, kind string
			mode        int32
			button      byte
			full        string
		}{
			{"idle", "furnace", 0, 2, ""},
			{"normal", "furnace", 0, 0, ""},
			{"half", "furnace", 0, 1, ""},
			{"emptyhotbar", "smoker", 2, 5, ""},
			{"offhand", "blast_furnace", 2, 40, ""},
			{"drop", "furnace", 4, 0, ""},
			{"throw", "furnace", 4, 1, ""},
			{"blocked", "furnace", 1, 0, "full"},
			{"partial", "furnace", 1, 0, "room"},
			{"taken", "furnace", 1, 0, ""},
			{"again", "smoker", 1, 0, ""},
			{"reverse", "blast_furnace", 1, 1, ""},
		} {
			m.command("clear @s")
			if i > 0 {
				m.command("setblock 7 162 8 air")
			}
			movingBorderReply(t, m.command("setblock 7 162 8 "+tc.kind), "commands.setblock.success")
			movingBorderReply(t, m.command("item replace block 7 162 8 container.2 with glass 4"), "commands.item.block.set.success")
			if tc.full != "" {
				movingBorderReply(t, m.command("give @s stone 2304"), "commands.give.success.single")
				if tc.full == "room" {
					m.command("item replace entity @s hotbar.8 with glass 62")
				}
			}
			// Fresh objectives count only this click. The statistics reply
			// reports cumulative values for counters touched since the last read.
			air := fmt.Sprintf("dust%d", i)
			made := fmt.Sprintf("made%d", i)
			for _, pair := range [][2]string{{air, "air"}, {made, "glass"}} {
				movingBorderReply(t, m.command("scoreboard objectives add "+pair[0]+" minecraft.crafted:minecraft."+pair[1]), "commands.scoreboard.objectives.add.success")
			}
			c := openBookMenu(m, 4300+int32(i))
			waitInventoryFrames(m, c.observe)
			giveAwardStats(t, m.client, "baseline", c.observe)
			c.seen = nil
			viewer := &crafterMenuViewer{peer: m.client, window: c.window}
			viewer.sendPredictedClick(t, c.state, 2, tc.button, tc.mode, server.ItemStack{}, false, nil)
			waitInventoryFrames(m, c.observe)
			v := editorBlockTag(m, [3]int32{7, 162, 8}, c.observe)
			stats := map[string]int32{}
			for _, k := range giveAwardStats(t, m.client, tc.label, c.observe) {
				if k.cat == 1 {
					key, _ := world.ItemName(k.id)
					stats[key] = k.val
				}
			}
			zeros := m.witness("if score @s " + air + " matches 0")
			goods := -1
			for _, n := range []int{4, 2, 1, 0} {
				if m.witness(fmt.Sprintf("if score @s %s matches %d", made, n)) {
					goods = n
					break
				}
			}
			row := fmt.Sprintf("%s %v %v %t %d | %v", tc.label, v["Items"], stats, zeros, goods, c.seen)
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
			c.close()
			waitInventoryFrames(m, func(conformance.Packet) {})
		}
		checkHiveRows(t, "result statistics", rows, "b2516ecd67e87bfebf0589cbd8bd6e9aa7c4c445cbda4c5f7c0344ea18b66da0")
		reference = rows
	})
}
