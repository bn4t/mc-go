//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

// A state change keeps the inventory live. Switching block types
// retires it, including switches within one family of storage blocks.
func TestStorageTurnParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(v *menuBlockProbeBB) {
		for _, tc := range []struct {
			block string
			menu  int32
			next  string
		}{
			{"furnace", 14, "smoker"},
			{"smoker", 22, "blast_furnace"},
			{"blast_furnace", 10, "furnace"},
			{"barrel", 2, "dispenser"},
			{"dispenser", 6, "dropper"},
			{"dropper", 6, "dispenser"},
			{"blue_shulker_box", 20, "red_shulker_box"},
			{"ender_chest", 2, "chest"},
			{"hopper", 16, "barrel"},
		} {
			v.t.Logf("%s to %s", tc.block, tc.next)
			v.set(tc.block)
			if tc.block != "ender_chest" {
				v.command("item replace block 8 -60 8 container.0 with diamond 3", "commands.item.block.set.success")
			}
			contents := func(full bool) {
				v.t.Helper()
				if tc.block == "ender_chest" {
					return
				}
				args := v.command("data get block 8 -60 8", "commands.data.block.query")
				if len(args) != 4 {
					v.t.Fatalf("bad container data %v", args)
				}
				rd := snbtReader{s: mobKBComponentTextBB(args[3])}
				tag, ok := rd.value().(map[string]any)
				if !ok || rd.truncated {
					v.t.Fatalf("bad container tag %s", rd.s)
				}
				slots, list := tag["Items"].([]any)
				if !full {
					// Empty shulker boxes may omit Items.
					if len(slots) != 0 || (!list && (tc.block != "blue_shulker_box" || tag["Items"] != nil)) {
						v.t.Fatalf("after swap %s", rd.s)
					}
					return
				}
				if len(slots) != 1 {
					v.t.Fatalf("after turn %s", rd.s)
				}
				it, _ := slots[0].(map[string]any)
				if it["id"] != "minecraft:diamond" || it["count"] != float64(3) || it["Slot"] != float64(0) {
					v.t.Fatalf("changed storage %s", rd.s)
				}
			}
			v.open(tc.menu)
			v.set(tc.block + "[facing=east]")
			v.check("turn")
			contents(true)
			v.set(tc.next)
			v.closed("swap")
			contents(false)
			v.set("stone")
			v.check("cleanup")
		}
	})
}

func TestStorageMenuRecreationParity(t *testing.T) {
	cases := append(storageMenuCasesBB(), menuBlockCaseBB{"crafting_table", 12}, menuBlockCaseBB{"anvil", 8}, menuBlockCaseBB{"chest", 2}, menuBlockCaseBB{"beacon", 9})
	files := map[string]string{"world/datapacks/rebuild/pack.mcmeta": `{"pack":{"description":"rebuild storage under an open menu","min_format":107,"max_format":107}}`}
	for i, tc := range cases {
		// Both writes must happen before another player tick.
		files[fmt.Sprintf("world/datapacks/rebuild/data/rebuild/function/test%d.mcfunction", i)] = "setblock 8 -60 8 air\nsetblock 8 -60 8 " + tc.block + "\nscoreboard players add @s Rebuilt 1\n"
	}
	withBlockMenuBB(t, files, func(v *menuBlockProbeBB) {
		v.command("scoreboard objectives add Rebuilt dummy", "commands.scoreboard.objectives.add.success")
		for i, tc := range cases {
			v.set(tc.block)
			v.open(tc.menu)
			v.command(fmt.Sprintf("function rebuild:test%d", i), "commands.function.scheduled.single")
			if got := v.playerScore("Rebuilt"); got != int64(i+1) {
				v.t.Fatalf("rebuilt %d", got)
			}
			retained := tc.block == "crafting_table" || tc.block == "anvil" || tc.block == "beacon"
			if retained {
				v.check("recreate " + tc.block)
			} else {
				v.closed("recreate " + tc.block)
			}
			v.set("stone")
			if retained {
				v.closed("cleanup")
			} else {
				v.check("cleanup")
			}
		}
	})
}
