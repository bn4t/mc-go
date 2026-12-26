//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

func TestTableBundleResultParity(t *testing.T) { checkCraftBundle(t, true, "PackBench") }
func TestGridBundleResultParity(t *testing.T)  { checkCraftBundle(t, false, "PackGrid") }

// Exercise the same result with zero through five units free, two
// outputs' worth of room, and an empty bundle. Compare all frames,
// the live inventory and each crafted-statistic receipt.
func checkCraftBundle(t *testing.T, table bool, actor string) {
	var reference []string
	runEntityReach(t, actor, func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		var off int16
		if table {
			off = 1
			prepareBookMenu(m)
			movingBorderReply(t, m.command("setblock 7 162 8 crafting_table"), "commands.setblock.success")
		} else {
			movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
		}
		v := playerCraftMover{m, &crafterMenuViewer{peer: m.client, state: 1}}
		v.put("hotbar.0 with oak_log 14")
		for i, qty := range []int{64, 63, 62, 61, 60, 59, 56, 0} {
			item := "bundle"
			if qty != 0 {
				item += fmt.Sprintf(`[bundle_contents=[{id:"minecraft:quartz",count:%d}]]`, qty)
			}
			v.put(fmt.Sprintf("hotbar.%d with %s", i+1, item))
		}
		c := &bookMenuCapture{m: m, window: 0, state: v.state, firstState: -1}
		if table {
			display := grantBookDisplay(m, "oak_planks")
			c = openBookMenu(m, 3742)
			waitInventoryFrames(m, c.observe)
			c.seen = nil
			c.place(display, true)
			v.window = c.window
		}
		var rows []string
		plank := craftMoveStack("oak_planks", 4)
		snap := func(label string) {
			waitInventoryFrames(m, c.observe)
			inv := m.query(m.client.EntityID, c.observe)["Inventory"]
			var credit int32
			for _, stat := range giveAwardStats(t, m.client, label, c.observe) {
				if stat.cat == 1 && stat.id == plank.ID {
					credit = stat.val
				}
			}
			row := fmt.Sprintf("%s credit=%d %v | %v", label, credit, inv, c.seen)
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("step %d got %s want %s", len(rows), row, reference[len(rows)])
			}
			rows = append(rows, row)
			c.seen = nil
		}
		click := func(slot int16, button byte, stale bool) {
			st := c.state
			if stale {
				st--
			}
			v.sendPredictedClick(t, st, slot, button, 0, server.ItemStack{}, false, nil)
			snap(fmt.Sprintf("%d-%d-%t", slot, button, stale))
		}
		if !table {
			click(36, 0, false)
			click(1, 0, false)
		} else {
			snap("grid")
		}
		// A stale click with room for only two must refuse the take. The
		// stale click with room for five must still store all four planks.
		for i := int16(0); i < 8; i++ {
			slot := 37 + off + i
			click(slot, 0, false)
			click(0, 0, i == 2 || i == 5)
			click(0, 1, false)
			if i == 6 {
				click(0, 0, false)
			}
			click(slot, 0, false)
		}
		// A partially filled bundle exchanges its remaining space against
		// the grid. Extract into an adjacent empty cell and take it back.
		for _, slot := range []int16{39 + off, 44 + off} {
			click(slot, 0, false)
			click(1, 0, false)
			click(2, 1, false)
			click(2, 0, false)
			click(1, 1, false)
			click(slot, 0, false)
		}
		digest := "908cf3a14829909187358f9ac097f1c615e6e4f02ad2754b7c355e45c3f7e885"
		if table {
			digest = "de8b819d2924692ea586613b838242fed29cf53a77cf562918206a2c24242c7a"
		}
		checkHiveRows(t, actor, rows, digest)
		reference = rows
	})
}
