//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

func TestFurnaceTickWireParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "FireClock", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		enableInventoryClock(m)
		var rows []string
		for i, tc := range []struct {
			kind, item        string
			total, spent, lit int
		}{
			{"furnace", "raw_iron", 200, 197, 0},
			{"blast_furnace", "raw_iron", 100, 98, 0},
			{"smoker", "beef", 100, 97, 0},
			{"furnace", "raw_iron", 200, 9, 3},
			{"smoker", "beef", 100, 99, 1},
			{"blast_furnace", "raw_iron", 37, 34, 3},
		} {
			pos := "7 162 8 "
			if i != 0 {
				m.command("setblock " + pos + "air")
			}
			movingBorderReply(t, m.command("setblock "+pos+tc.kind), "commands.setblock.success")
			m.command("item replace block " + pos + "container.0 with " + tc.item + " 2")
			if tc.lit == 0 || i == 4 {
				m.command("item replace block " + pos + "container.1 with coal 2")
			}
			m.command(fmt.Sprintf("data merge block %s{cooking_total_time:%ds,cooking_time_spent:%ds,lit_time_remaining:%ds,lit_total_time:%ds}", pos, tc.total, tc.spent, tc.lit, tc.lit*10))
			c := openBookMenu(m, 2540+int32(i))
			snap := func(label string) {
				t.Helper()
				waitInventoryFrames(m, c.observe)
				v := editorBlockTag(m, [3]int32{7, 162, 8}, c.observe)
				row := fmt.Sprintf("%d.%s %v %v %v %v %v %v | %v", i, label,
					v["lit_time_remaining"], v["lit_total_time"], v["cooking_time_spent"], v["cooking_total_time"], v["Items"], v["RecipesUsed"], c.seen)
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
				c.seen = nil
			}
			snap("open")
			snap("paused")
			for j := 1; j <= 7; j++ {
				stepColdAllayHeld(t, m.movingBorderDriver, 1, c.observe)
				snap(fmt.Sprint(j))
			}
			c.close()
		}
		checkHiveRows(t, "furnace tick", rows, "16901ed43dda4f4c804b701afc5a2c8c111297b74e7ccaebf995118d98d3ccb1")
		reference = rows
	})
}
