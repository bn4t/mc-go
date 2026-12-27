//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

func TestHopperMachineInputParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "Receiver", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		type setup struct {
			label  string
			start  int
			item   string
			locked bool
		}
		cases := []setup{{"empty", 0, "", false}, {"busy", 6, "oak_planks 2", false}, {"short", 6, "", false}, {"normal", 11, "", false}, {"long", 12, "", false}, {"locked", 0, "", true}, {"stock", 0, "sand 3", false}}
		n := len(cases)
		cases = append(cases, cases...)
		pos := func(i, j int) [3]int32 { return [3]int32{int32(3 + j), int32(174 + i/3*4), int32(3 + i%3*4)} }
		coord := func(p [3]int32) string { return fmt.Sprintf("%d %d %d ", p[0], p[1], p[2]) }
		set := func(p [3]int32, k string) {
			movingBorderReply(t, m.command("setblock "+coord(p)+k), "commands.setblock.success")
		}
		item := func(p [3]int32, what string) {
			if what != "" {
				movingBorderReply(t, m.command("item replace block "+coord(p)+"container.0 with "+what), "commands.item.block.set.success")
			}
		}
		for i, tc := range cases {
			src, dst := pos(i, 0), pos(i, 1)
			set(pos(i, 2), "barrel")
			set(dst, fmt.Sprintf("hopper[facing=east,enabled=%t]{TransferCooldown:%d}", !tc.locked, tc.start))
			item(dst, tc.item)
			if tc.locked {
				p := dst
				p[2]++
				set(p, "redstone_block")
			}
			if i < n {
				set(src, "dropper[facing=east]")
				item(src, "oak_planks 2")
			} else {
				set(src, "crafter[orientation=east_up]")
				item(src, "oak_log")
			}
			p := src
			p[2]--
			set(p, "redstone_block")
		}
		for j, num := range []int64{0, 3, 1, 1, 5, 1, 1} {
			if num != 0 {
				stepColdAllayHeld(t, m.movingBorderDriver, num, func(conformance.Packet) {})
			}
			for i, tc := range cases {
				a, b := pos(i, 0), pos(i, 1)
				if !m.witness(fmt.Sprintf("if block %shopper[enabled=%t]", coord(b), !tc.locked)) {
					t.Fatalf("case %d step %d enable mismatch", i, j)
				}
				u, v, w := editorBlockTag(m, a, nil), editorBlockTag(m, b, nil), editorBlockTag(m, pos(i, 2), nil)
				row := fmt.Sprintf("%d.%s.%d %v | %v %v | %v", i/n, tc.label, j, u["Items"], v["TransferCooldown"], v["Items"], w["Items"])
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(t, "dropper and crafter input", rows, "2808f25da99aa25e14c2ae2b3542cc2a47f102d48dddc23f5916efa359ea4d0a")
		reference = rows
	})
}
