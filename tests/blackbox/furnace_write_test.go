//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
)

func TestFurnaceTimerWriteParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "WriteTimer", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		spot := [3]int32{7, 162, 8}
		const pos = "7 162 8 "
		const timer = "{lit_time_remaining:18s,lit_total_time:20s,cooking_time_spent:13s,cooking_total_time:42s}"
		const setBlock, mergeTag = 3, 4
		var rows []string
		for i, tc := range []struct {
			label, kind, old string
			slot             int
			next             string
		}{
			{"same", "smoker", "beef 2", 0, "beef 2"},
			{"less", "smoker", "beef 2", 0, "beef"},
			{"more", "smoker", "beef", 0, "beef 3"},
			{"new", "smoker", "beef 2", 0, "porkchop 2"},
			{"different", "smoker", "beef 2", 0, "beef[custom_name='Tea'] 2"},
			{"samecomp", "smoker", "beef[custom_name='Tea']", 0, "beef[custom_name='Tea'] 2"},
			{"none", "smoker", "beef 2", 0, "air"},
			{"empty", "smoker", "", 0, "air"},
			{"fresh", "smoker", "", 0, "beef"},
			{"wrong", "smoker", "beef", 0, "stone"},
			{"furn", "furnace", "sand", 0, "raw_iron"},
			{"blast", "blast_furnace", "raw_iron", 0, "raw_gold"},
			{"fuel", "furnace", "sand", 1, "coal"},
			{"out", "furnace", "sand", 2, "glass"},
			{"samekind", "smoker", "beef", setBlock, "smoker[facing=south]"},
			{"otherkind", "smoker", "beef", setBlock, "furnace"},
			{"kindlit", "smoker", "beef", setBlock, "smoker[lit=true]"},
			{"kindmeta", "smoker", "beef", setBlock, "smoker[facing=south]{CustomName:'Tea'}"},
			{"edit", "smoker", "beef", mergeTag, `{Items:[{Slot:0b,id:"minecraft:porkchop",count:1}]}`},
			{"remove", "smoker", "beef", mergeTag, "{Items:[]}"},
		} {
			if i != 0 {
				m.command("setblock " + pos + "air")
			}
			movingBorderReply(t, m.command(fmt.Sprintf("setblock %s%s[lit=true]", pos, tc.kind)), "commands.setblock.success")
			if tc.old != "" {
				m.command("item replace block " + pos + "container.0 with " + tc.old)
			}
			m.command("data merge block " + pos + timer)
			block := tc.kind
			for j := 0; j <= 2; j++ {
				switch j {
				case 1:
					switch tc.slot {
					case setBlock:
						m.command("setblock " + pos + tc.next)
						block, _, _ = strings.Cut(tc.next, "{")
					case mergeTag:
						m.command("data merge block " + pos + tc.next)
					default:
						m.command(fmt.Sprintf("item replace block %scontainer.%d with %s", pos, tc.slot, tc.next))
					}
				case 2:
					stepColdAllayHeld(t, m.movingBorderDriver, 1, func(conformance.Packet) {})
				}
				v := editorBlockTag(m, spot, nil)
				if !m.witness("if block " + pos + block) {
					t.Fatalf("%s at %d missing %s", tc.label, j, block)
				}
				row := fmt.Sprintf("%s.%d %v %v %v %v %v %v", tc.label, j,
					v["lit_time_remaining"], v["lit_total_time"], v["cooking_time_spent"], v["cooking_total_time"], v["Items"], v["CustomName"])
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
		}
		checkHiveRows(t, "furnace timer writes", rows, "013f5118ea4529d63d19408b671ae4d5de79f70592fda34e8822e34c8f1b2ffc")
		reference = rows
	})
}
