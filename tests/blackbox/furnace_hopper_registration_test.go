//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

func TestFurnaceHopperRegistrationParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "FirstFeeder", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		type setup struct{ label, direction, input, fuel, result, source string }
		cases := []setup{
			{"side", "side", "sand 2", "", "", "coal 2"},
			{"input", "top", "", "coal 2", "", "sand 2"},
			{"below", "below", "sand 2", "lava_bucket", "", ""},
			{"sponge", "below", "wet_sponge 2", "lava_bucket", "", ""},
			{"output", "below", "sand 2", "coal 2", "", ""},
			{"full", "below", "sand 2", "coal 2", "glass 64", ""},
			{"cold", "top", "", "", "glass", "sand 3"},
			{"wet", "side", "wet_sponge", "", "", "lava_bucket"},
		}
		// The last two groups remove and replace the first block,
		// reversing the order without changing the final layout.
		orig := len(cases)
		for i := 1; i < 4; i++ {
			cases = append(cases, cases[:orig]...)
		}
		pos := func(i int) ([3]int32, [3]int32) {
			base := [3]int32{int32((i%5)*3 + 2), int32(174 + i/5*4), 4}
			hopper := base
			switch cases[i].direction {
			case "side":
				hopper[0]--
			case "top":
				hopper[1]++
			case "below":
				hopper[1]--
			}
			return base, hopper
		}
		coord := func(p [3]int32) string { return fmt.Sprintf("%d %d %d ", p[0], p[1], p[2]) }
		replace := func(p [3]int32, slot int, item string) {
			if item != "" {
				m.command(fmt.Sprintf("item replace block %scontainer.%d with %s", coord(p), slot, item))
			}
		}
		for i, tc := range cases {
			base, hopper := pos(i)
			furnaceFirst := (i/orig)%2 == 0
			kind := "hopper[facing=east]{TransferCooldown:0}"
			if tc.direction == "top" {
				kind = "hopper[facing=down]{TransferCooldown:0}"
			}
			set := func(p [3]int32, k string) {
				movingBorderReply(t, m.command("setblock "+coord(p)+k), "commands.setblock.success")
			}
			if furnaceFirst {
				set(base, "furnace")
				set(hopper, kind)
			} else {
				set(hopper, kind)
				set(base, "furnace")
			}
			switch i / orig {
			case 2:
				set(base, "air")
				set(base, "furnace")
			case 3:
				set(hopper, "air")
				set(hopper, kind)
			}
			for slot, item := range []string{tc.input, tc.fuel, tc.result} {
				replace(base, slot, item)
			}
			m.command("data merge block " + coord(base) + "{cooking_time_spent:41s,cooking_total_time:42s}")
			replace(hopper, 0, tc.source)
		}
		var rows []string
		for j, n := range []int64{0, 1, 1, 7} {
			if n > 0 {
				stepColdAllayHeld(t, m.movingBorderDriver, n, func(conformance.Packet) {})
			}
			for i, tc := range cases {
				base, hopper := pos(i)
				v := editorBlockTag(m, base, nil)
				h := editorBlockTag(m, hopper, nil)
				enabled := m.witness("if block " + coord(hopper) + "hopper[enabled=true]")
				if !enabled {
					t.Fatalf("unexpected disabled hopper %d step %d", i, j)
				}
				row := fmt.Sprintf("%d.%s.%d %v %v %v %v | %v %v %v", i/orig, tc.label, j, v["lit_time_remaining"], v["cooking_time_spent"], v["cooking_total_time"], v["Items"], h["TransferCooldown"], h["Items"], enabled)
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(t, "furnace placement order", rows, "af514edc055488e137d3687fa838e7ba4f84d581230635d4d88ecd3aae4abcd0")
		reference = rows
	})
}
