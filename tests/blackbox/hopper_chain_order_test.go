//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

func TestHopperChainOrderParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "TransferOrder", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		type setup struct {
			label   string
			start   int
			item    string
			enabled bool
		}
		cases := []setup{
			{"empty", 0, "", true}, {"fresh", -1, "", true}, {"onetime", 1, "", true},
			{"stock", 0, "sand 2", true}, {"different", 0, "coal", true},
			{"short", 4, "", true}, {"normal", 8, "", true}, {"long", 9, "", true},
			{"custom", 12, "", true}, {"busy", 4, "sand 2", true}, {"powered", 0, "", false},
		}
		n := len(cases)
		cases = append(cases, cases...)
		pos := func(i, j int) [3]int32 { return [3]int32{int32(2 + j), int32(172 + (i/4)*3), int32((i%4)*3 + 2)} }
		coord := func(p [3]int32) string { return fmt.Sprintf("%d %d %d ", p[0], p[1], p[2]) }
		set := func(p [3]int32, what string) {
			movingBorderReply(t, m.command("setblock "+coord(p)+what), "commands.setblock.success")
		}
		item := func(p [3]int32, what string) {
			if what != "" {
				m.command("item replace block " + coord(p) + "container.0 with " + what)
			}
		}
		for i, tc := range cases {
			a, b := pos(i, 0), pos(i, 1)
			source := "hopper[facing=east]{TransferCooldown:0}"
			dst := fmt.Sprintf("hopper[facing=east]{TransferCooldown:%d}", tc.start)
			if !tc.enabled {
				dst = "hopper[facing=east,enabled=false]{TransferCooldown:0}"
			}
			if i < n {
				set(a, source)
				set(b, dst)
			} else {
				set(b, dst)
				set(a, source)
			}
			set(pos(i, 2), "barrel")
			if !tc.enabled {
				p := b
				p[2]++
				set(p, "redstone_block")
			}
			item(a, "sand 3")
			item(b, tc.item)
		}
		for step, num := range []int64{0, 1, 1, 5, 1, 1, 6, 1, 1} {
			if num != 0 {
				stepColdAllayHeld(t, m.movingBorderDriver, num, func(conformance.Packet) {})
			}
			for i, tc := range cases {
				a, b := pos(i, 0), pos(i, 1)
				if !m.witness("if block "+coord(a)+"hopper[enabled=true]") || !m.witness(fmt.Sprintf("if block %shopper[enabled=%t]", coord(b), tc.enabled)) {
					t.Fatalf("case %d step %d enable mismatch", i, step)
				}
				u, v, w := editorBlockTag(m, a, nil), editorBlockTag(m, b, nil), editorBlockTag(m, pos(i, 2), nil)
				row := fmt.Sprintf("%d.%s.%d %v %v | %v %v | %v", i/n, tc.label, step, u["TransferCooldown"], u["Items"], v["TransferCooldown"], v["Items"], w["Items"])
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(t, "hopper chain", rows, "cbfca9cc1d8315a36682dc554a003634556dd0c4eb4dac7aff3600f04ad4b0aa")
		reference = rows
	})
}
