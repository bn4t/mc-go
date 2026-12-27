//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

func TestFurnaceCrafterFeedParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "ForgeInput", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		type setup struct{ label, face, input, fuel, craft string }
		cases := []setup{
			{"bucket", "east_up", "", "", "bucket"},
			{"two", "east_up", "", "bucket", "bucket"},
			{"logs", "east_up", "", "", "planks"},
			{"partial", "east_up", "", "oak_planks 62", "planks"},
			{"blocked", "east_up", "", "coal", "planks"},
			{"above", "down_east", "", "", "planks"},
			{"below", "up_east", "", "", "planks"},
			{"topbucket", "down_east", "", "", "bucket"},
			{"same", "down_east", "oak_planks 60", "", "planks"},
			{"hot", "east_up", "raw_iron 2", "", "planks"},
		}
		pos := func(i int) ([3]int32, [3]int32, [3]int32) {
			base := [3]int32{int32((i%3)*5 + 3), int32(176 + i/3*6), 4}
			c := base
			switch cases[i].face {
			case "east_up":
				c[0]--
			case "down_east":
				c[1]++
			case "up_east":
				c[1]--
			}
			power := c
			power[2]--
			return base, c, power
		}
		coord := func(p [3]int32) string { return fmt.Sprintf("%d %d %d ", p[0], p[1], p[2]) }
		replace := func(p [3]int32, slot int, item string) {
			if item != "" {
				m.command(fmt.Sprintf("item replace block %scontainer.%d with %s", coord(p), slot, item))
			}
		}
		for i, tc := range cases {
			base, c, power := pos(i)
			movingBorderReply(t, m.command("setblock "+coord(base)+"furnace"), "commands.setblock.success")
			for slot, item := range []string{tc.input, tc.fuel} {
				replace(base, slot, item)
			}
			m.command("data merge block " + coord(base) + "{cooking_time_spent:23s,cooking_total_time:42s}")
			movingBorderReply(t, m.command("setblock "+coord(c)+"crafter[orientation="+tc.face+"]"), "commands.setblock.success")
			if tc.craft == "bucket" {
				for _, n := range []int{0, 2, 4} {
					replace(c, n, "iron_ingot")
				}
			} else {
				replace(c, 0, "oak_log")
			}
			movingBorderReply(t, m.command("setblock "+coord(power)+"redstone_block"), "commands.setblock.success")
		}
		for j, n := range []int64{0, 3, 1, 1} {
			if n > 0 {
				stepColdAllayHeld(t, m.movingBorderDriver, n, func(conformance.Packet) {})
			}
			for i, tc := range cases {
				base, c, _ := pos(i)
				v := editorBlockTag(m, base, nil)
				h := editorBlockTag(m, c, nil)
				row := fmt.Sprintf("%s.%d %v %v %v %v | %v", tc.label, j,
					v["lit_time_remaining"], v["cooking_time_spent"], v["cooking_total_time"], v["Items"], h["Items"])
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(t, "crafter to furnace", rows, "413ca5fd0f6f81d3e0f1177f43ee0d10ef401902ac0b4691ae42dcbec5c325fc")
		reference = rows
	})
}
