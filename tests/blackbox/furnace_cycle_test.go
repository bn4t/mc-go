//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

type furnaceCycleCase struct {
	label, kind, input, fuel, out string
	spent, total, left            int
	lit                           bool
}

// Each row includes the block's lit property separately from its
// persisted heat. Load deliberately inconsistent pairs too.
func checkFurnaceCycle(t *testing.T, actor string, cases []furnaceCycleCase, digest string) {
	t.Helper()
	var reference []string
	runInitiallyFrozen(t, actor, func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		spot := [3]int32{7, 162, 8}
		const pos = "7 162 8 "
		var rows []string
		for i, tc := range cases {
			if i != 0 {
				m.command("setblock " + pos + "air")
			}
			movingBorderReply(t, m.command(fmt.Sprintf("setblock %s%s[lit=%t]", pos, tc.kind, tc.lit)), "commands.setblock.success")
			for slot, item := range []string{tc.input, tc.fuel, tc.out} {
				if item != "" {
					m.command(fmt.Sprintf("item replace block %scontainer.%d with %s", pos, slot, item))
				}
			}
			m.command(fmt.Sprintf("data merge block %s{lit_time_remaining:%ds,lit_total_time:%ds,cooking_time_spent:%ds,cooking_total_time:%ds}", pos, tc.left, tc.left*20, tc.spent, tc.total))
			for j := 0; j <= 3; j++ {
				if j > 0 {
					stepColdAllayHeld(t, m.movingBorderDriver, 1, func(conformance.Packet) {})
				}
				v := editorBlockTag(m, spot, nil)
				on := m.witness("if block " + pos + tc.kind + "[lit=true]")
				if !on && !m.witness("if block "+pos+tc.kind+"[lit=false]") {
					t.Fatalf("%s missing block", tc.label)
				}

				row := fmt.Sprintf("%s.%d %t %v %v %v %v %v %v", tc.label, j, on,
					v["lit_time_remaining"], v["lit_total_time"], v["cooking_time_spent"], v["cooking_total_time"],
					v["Items"], v["RecipesUsed"])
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

func TestFurnaceCycleParity(t *testing.T) {
	checkFurnaceCycle(t, "CookTimer", []furnaceCycleCase{
		{"cold", "furnace", "raw_iron 2", "coal", "", 198, 200, 0, false},
		{"burn", "furnace", "raw_iron 2", "coal", "", 197, 200, 1, true},
		{"done", "blast_furnace", "raw_iron 2", "coal", "iron_ingot 62", 98, 100, 0, false},
		{"short", "smoker", "beef 2", "coal", "", 1, 3, 0, false},
		{"equal", "smoker", "beef 2", "coal", "", 3, 3, 0, false},
		{"over", "furnace", "sand", "coal", "", 202, 200, 0, false},
		{"zero", "furnace", "sand", "coal", "", 0, 0, 0, false},
		{"negative", "blast_furnace", "raw_iron", "coal", "", -2, -1, 0, false},
		{"none", "smoker", "beef", "", "", 7, 100, 0, false},
		{"cool", "smoker", "beef", "", "", 7, 100, 2, true},
		{"trim", "smoker", "beef", "", "", 119, 100, 0, false},
		{"nonfuel", "smoker", "beef", "stone", "", 7, 100, 0, false},
		{"empty", "smoker", "", "coal", "", 7, 100, 0, false},
		{"idle", "smoker", "", "", "", 7, 100, 0, false},
		{"wronginput", "furnace", "dirt", "coal", "", 7, 200, 0, false},
		{"wrongoutput", "furnace", "raw_iron", "coal", "diamond", 7, 200, 0, false},
		{"full", "furnace", "raw_iron", "coal", "iron_ingot 64", 7, 200, 0, false},
		{"named", "furnace", "raw_iron", "coal", "iron_ingot[custom_name='Fancy']", 199, 200, 0, false},
		{"hotfull", "furnace", "raw_iron", "", "iron_ingot 64", 7, 200, 3, true},
		{"last", "furnace", "raw_iron", "", "iron_ingot", 199, 200, 1, true},
		{"still", "furnace", "raw_iron", "", "iron_ingot", 199, 200, 2, true},
		{"dry", "furnace", "wet_sponge", "bucket", "", 199, 200, 2, true},
		{"drylava", "furnace", "wet_sponge", "lava_bucket", "", 199, 200, 0, false},
		{"lava", "furnace", "sand", "lava_bucket", "", 199, 200, 0, false},
		{"spongetwo", "furnace", "wet_sponge", "bucket 2", "", 199, 200, 2, true},
		{"spongefuel", "furnace", "wet_sponge", "coal 2", "", 199, 200, 0, false},
		{"hotidle", "furnace", "", "", "", 7, 200, 2, true},
		{"unlit", "furnace", "sand", "coal", "", 197, 200, 2, false},
		{"wronglit", "furnace", "sand", "", "", 6, 200, 0, true},
		{"lavafast", "blast_furnace", "raw_iron", "lava_bucket", "", 98, 100, 0, false},
	}, "c40a51c5bafc6abefbce5f8a49b391a8d7a19d0149ce2567861a9c115988d205")
}

func TestFurnaceLimitsParity(t *testing.T) {
	checkFurnaceCycle(t, "KilnTimer", []furnaceCycleCase{
		{"split", "furnace", "sand", "stick", "", 25, 26, 0, false},
		{"tap", "furnace", "sand", "bamboo", "", 25, 26, 0, false},
		{"blast", "blast_furnace", "raw_iron", "bamboo", "", 25, 26, 0, false},
		{"fish", "smoker", "salmon", "bamboo", "", 10, 11, 0, false},
		{"wronghot", "furnace", "dirt", "", "", 17, 200, 3, true},
		{"wronghotfuel", "furnace", "dirt", "coal", "", 17, 200, 3, true},
		{"wrongnofuel", "furnace", "dirt", "", "", 17, 200, 0, false},
		{"negative", "furnace", "sand", "", "", -3, 200, 0, false},
		{"negativetotal", "furnace", "sand", "", "", 17, -3, 0, false},
		{"zerototal", "furnace", "sand", "", "", 17, 0, 0, false},
		{"emptyinput", "furnace", "", "coal", "", 9, 200, 1, true},
		{"negatives", "furnace", "sand", "coal", "", 7, 200, -2, false},
		{"badfuel", "furnace", "raw_iron", "stone", "", 198, 200, 2, true},
		{"badfull", "furnace", "sand", "coal", "glass 64", 199, 200, 1, true},
		{"comp", "furnace", "sand[custom_name='Sand'] 2", "coal", "glass", 199, 200, 0, false},
		{"compout", "furnace", "sand", "coal", "glass[max_stack_size=60]", 199, 200, 0, false},
		{"warm", "furnace", "sand", "coal", "glass 63", 199, 200, 0, false},
		{"sponge", "furnace", "wet_sponge", "bucket[custom_name='Tea']", "", 199, 200, 2, true},
		{"wet", "furnace", "wet_sponge 2", "bucket", "sponge 63", 199, 200, 2, true},
		{"lamp", "furnace", "sand", "lava_bucket[custom_name='Tea']", "", 12, 13, 0, false},
		{"wood", "furnace", "oak_log", "oak_planks", "", 199, 200, 0, false},
		{"cactus", "furnace", "cactus", "dried_kelp_block", "", 199, 200, 0, false},
	}, "dc248f79ce60bdd7552fb6b1003148dfc27ab08abcea762bd8b0064cc5d25080")
}
