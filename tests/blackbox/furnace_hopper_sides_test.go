//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

type furnaceHopperCase struct {
	label, direction, input, fuel, result, source string
}

func TestFurnaceHopperSidesParity(t *testing.T) {
	checkFurnaceHoppers(t, "FeedClock", []furnaceHopperCase{
		{"putbucket", "side", "", "", "", "bucket 3"},
		{"addbucket", "side", "", "bucket", "", "bucket 2"},
		{"blockbucket", "side", "", "coal", "", "bucket"},
		{"putwater", "side", "", "", "", "water_bucket"},
		{"putlava", "side", "", "", "", "lava_bucket"},
		{"putboat", "side", "", "", "", "bamboo_raft"},
		{"putlog", "side", "", "", "", "cherry_log 3"},
		{"putstem", "side", "", "", "", "warped_stem 3"},
		{"putraw", "side", "", "", "", "raw_iron"},
		{"pullbucket", "below", "", "bucket", "", ""},
		{"pullstack", "below", "", "bucket 3", "", ""},
		{"pullwater", "below", "", "water_bucket", "", ""},
		{"pulllava", "below", "", "lava_bucket", "", ""},
		{"pullmilk", "below", "", "milk_bucket", "", ""},
		{"pullcoal", "below", "", "coal", "", ""},
		{"pullsolid", "below", "", "sand", "", ""},
		{"pullinput", "below", "bucket", "", "", ""},
		{"both", "below", "", "bucket", "stone 2", ""},
		{"twice", "below", "", "water_bucket", "glass", ""},
		{"fallback", "below", "", "bucket", "stone", ""},
		{"topstick", "top", "", "", "", "stick 2"},
		{"topbucket", "top", "", "", "", "bucket 2"},
		{"topinput", "top", "", "", "", "sand 3"},
		{"addinput", "top", "sand 2", "", "", "sand 3"},
		{"namedinput", "top", "sand[custom_name='Tea'] 2", "", "", "sand 3"},
	}, "a2d58df2af12862a1fd809363fbe08a90ac69279a818c9dd65b18a1682328492")
}

func TestFurnaceHopperOptionsParity(t *testing.T) {
	checkFurnaceHoppers(t, "NextFeeder", []furnaceHopperCase{
		{"first", "side", "", "", "", "sand 3"},
		{"locked", "side", "", "coal 6", "", "sand 3"},
		{"choose", "top", "sand 8", "", "", "coal 3"},
		{"dist", "side", "", "bucket", "", "bucket 2"},
		{"crate", "side", "", "coal 64", "", "sand 3"},
		{"takeother", "below", "", "bucket 4", "glass 2", ""},
		{"putother", "side", "", "", "", "bucket[custom_name='Tea'] 2"},
		{"takenamed", "below", "", "bucket[custom_name='Tea'] 2", "", ""},
		{"takefish", "below", "", "salmon_bucket", "", ""},
		{"takepowder", "below", "", "powder_snow_bucket", "", ""},
		{"capped", "side", "", "coal[max_stack_size=3] 3", "", "coal[max_stack_size=3] 3"},
		{"last", "side", "", "coal[max_stack_size=3] 2", "", "coal[max_stack_size=3] 3"},
		{"inputfull", "top", "sand[max_stack_size=3] 3", "", "", "sand[max_stack_size=3] 3"},
		{"inputend", "top", "sand[max_stack_size=3] 2", "", "", "sand[max_stack_size=3] 3"},
		{"inputroom", "top", "sand 63", "", "", "sand 3"},
		{"cappedpull", "below", "", "bucket", "glass[max_stack_size=3] 3", "glass[max_stack_size=3] 3"},
		{"cappedcup", "below", "", "bucket[max_stack_size=3] 3", "", "bucket[max_stack_size=3] 3"},
		{"warm", "below", "sand 2", "lava_bucket", "", ""},
		{"warm2", "below", "wet_sponge 2", "lava_bucket", "", ""},
		{"spre", "side", "sand 2", "", "", "coal 2"},
		{"inpre", "top", "", "coal 2", "", "sand 2"},
		{"starve", "side", "sand 2", "", "", "bucket 2"},
		{"lastchar", "below", "sand 2", "coal", "", ""},
	}, "7006fd608cbec8f97af53a4eb3fd22078f0eb36eef788cf9a925ebaee2d00a7b")
}

// Place the furnace before its hopper. Check both inventories before
// any transfer, after the first tick and after the eight-tick cooldown.
func checkFurnaceHoppers(t *testing.T, actor string, cases []furnaceHopperCase, digest string) {
	t.Helper()
	var reference []string
	runInitiallyFrozen(t, actor, func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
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
			movingBorderReply(t, m.command("setblock "+coord(base)+"furnace"), "commands.setblock.success")
			for slot, item := range []string{tc.input, tc.fuel, tc.result} {
				replace(base, slot, item)
			}
			m.command("data merge block " + coord(base) + "{cooking_time_spent:13s,cooking_total_time:42s}")
			kind := "hopper[facing=east]{TransferCooldown:0}"
			if tc.direction == "top" {
				kind = "hopper[facing=down]{TransferCooldown:0}"
			}
			movingBorderReply(t, m.command("setblock "+coord(hopper)+kind), "commands.setblock.success")
			replace(hopper, 0, tc.source)
			switch tc.label {
			case "first", "locked", "crate", "dist":
				replace(hopper, 1, "coal 3")
			case "choose":
				replace(hopper, 1, "sand 3")
			case "warm2":
				m.command("data merge block " + coord(base) + "{cooking_time_spent:41s}")
			case "cappedpull", "cappedcup":
				for j := 1; j < 5; j++ {
					replace(hopper, j, "dirt 64")
				}
			case "fallback":
				for j := 0; j < 4; j++ {
					replace(hopper, j, "dirt 64")
				}
				replace(hopper, 4, "bucket")
			}
		}
		for j, n := range []int64{0, 1, 8} {
			if n > 0 {
				stepColdAllayHeld(t, m.movingBorderDriver, n, func(conformance.Packet) {})
			}
			for i, tc := range cases {
				base, hopper := pos(i)
				v := editorBlockTag(m, base, nil)
				h := editorBlockTag(m, hopper, nil)
				row := fmt.Sprintf("%s.%d %v %v %v | %v %v", tc.label, j,
					v["cooking_time_spent"], v["cooking_total_time"], v["Items"], h["TransferCooldown"], h["Items"])
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(t, actor, rows, digest)
		reference = rows
	})
}
