//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

type furnaceClickCase struct {
	label, kind, input, fuel, result, hotbar, main string
	steps                                          []tableInputStep
}

func TestFurnaceShiftWireParity(t *testing.T) {
	runFurnaceClicks(t, "QuickBake", []furnaceClickCase{
		{"ore", "furnace", "", "", "", "raw_iron 4", "", []tableInputStep{{30, 0, 1}}},
		{"coal", "furnace", "", "", "", "coal 4", "", []tableInputStep{{30, 0, 1}}},
		{"log", "furnace", "", "", "", "oak_log 5", "", []tableInputStep{{30, 0, 1}}},
		{"button", "furnace", "", "", "", "birch_button 12", "", []tableInputStep{{30, 0, 1}}},
		{"shelf", "furnace", "", "", "", "mangrove_shelf 8", "", []tableInputStep{{30, 0, 1}}},
		{"boat", "smoker", "", "", "", "bamboo_raft", "", []tableInputStep{{30, 0, 1}}},
		{"kelp", "smoker", "", "", "", "dried_kelp_block 3", "", []tableInputStep{{30, 0, 1}}},
		{"fplank", "furnace", "", "", "", "cherry_planks 2", "", []tableInputStep{{30, 0, 1}}},
		{"bucket", "furnace", "", "", "", "bucket 3", "", []tableInputStep{{30, 0, 1}}},
		{"stone", "furnace", "", "", "", "stone 6", "", []tableInputStep{{30, 0, 1}}},
		{"cold", "blast_furnace", "", "", "", "quartz 7", "", []tableInputStep{{30, 0, 1}}},
		{"wrong", "smoker", "", "", "", "raw_iron 7", "", []tableInputStep{{30, 0, 1}}},
		{"normal", "smoker", "", "", "", "beef 5", "", []tableInputStep{{30, 0, 1}}},
		{"wrongwood", "smoker", "", "", "", "oak_log 3", "", []tableInputStep{{30, 0, 1}}},
		{"crimson", "smoker", "", "", "", "crimson_planks 3", "", []tableInputStep{{30, 0, 1}}},
		{"main", "smoker", "", "", "", "", "quartz 7", []tableInputStep{{3, 0, 1}}},
		{"merge", "smoker", "", "", "", "quartz 7", "quartz 61", []tableInputStep{{30, 0, 1}}},
		{"lit", "furnace", "raw_iron 2", "coal 4", "", "raw_iron 3", "", []tableInputStep{{30, 0, 1}}},
		{"double", "furnace", "oak_log 62", "oak_log 3", "", "oak_log 4", "", []tableInputStep{{30, 0, 1}}},
		{"overflow", "furnace", "oak_log 64", "", "", "oak_log 3", "", []tableInputStep{{30, 0, 1}}},
		{"blocked", "furnace", "sand", "", "", "oak_log 4", "", []tableInputStep{{30, 0, 1}}},
		{"coalblocked", "smoker", "", "bamboo", "", "coal 4", "", []tableInputStep{{30, 0, 1}}},
		{"empty", "furnace", "raw_iron 2", "", "", "", "", []tableInputStep{{30, 0, 1}}},
		{"emptyinput", "furnace", "", "", "", "raw_iron 3", "", []tableInputStep{{0, 0, 1}}},
		{"emptyfuel", "furnace", "", "", "", "coal 3", "", []tableInputStep{{1, 0, 1}}},
		{"emptyout", "furnace", "", "", "", "iron_ingot 3", "", []tableInputStep{{2, 0, 1}}},
		{"take", "furnace", "sand 2", "coal 3", "glass 4", "", "", []tableInputStep{{0, 0, 1}}},
		{"takefuel", "smoker", "beef 3", "coal 3", "cooked_beef 4", "", "", []tableInputStep{{1, 0, 1}}},
		{"result", "blast_furnace", "raw_iron 2", "coal 3", "iron_ingot 4", "", "", []tableInputStep{{2, 0, 1}}},
		{"joinresult", "smoker", "", "", "cooked_beef 5", "cooked_beef 63", "cooked_beef 60", []tableInputStep{{2, 0, 1}}},
		{"joininput", "smoker", "beef 7", "", "", "beef 63", "beef 60", []tableInputStep{{0, 0, 1}}},
	}, "80fdd0ba864043466b65309ef792516d8efc99bf67e5c652f6c715cbc436f8c9")
}

func TestFurnaceClickWireParity(t *testing.T) {
	runFurnaceClicks(t, "ClickBake", []furnaceClickCase{
		{"empty", "furnace", "", "", "", "", "", []tableInputStep{{0, 0, 0}, {1, 0, 0}, {2, 0, 0}}},
		{"take", "furnace", "sand 4", "", "", "", "", []tableInputStep{{0, 0, 0}, {0, 0, 0}}},
		{"half", "smoker", "beef 7", "", "", "", "", []tableInputStep{{0, 1, 0}, {0, 1, 0}, {0, 0, 0}}},
		{"wrong", "smoker", "", "", "", "raw_iron 7", "", []tableInputStep{{30, 0, 0}, {0, 0, 0}}},
		{"topup", "smoker", "beef 7", "", "", "beef 3", "", []tableInputStep{{30, 0, 0}, {0, 0, 0}}},
		{"exchange", "smoker", "beef 7", "", "", "salmon 3", "", []tableInputStep{{30, 0, 0}, {0, 0, 0}, {0, 1, 0}}},
		{"swap", "blast_furnace", "raw_iron 5", "", "", "raw_gold 2", "", []tableInputStep{{0, 0, 2}, {0, 1, 2}}},
		{"swapair", "blast_furnace", "", "", "", "raw_gold 2", "", []tableInputStep{{0, 0, 2}, {0, 0, 2}}},
		{"fuel", "furnace", "", "", "", "coal 6", "", []tableInputStep{{30, 0, 0}, {1, 0, 0}, {1, 1, 0}, {1, 0, 0}}},
		{"badfuel", "furnace", "", "", "", "sand 6", "", []tableInputStep{{30, 0, 0}, {1, 0, 0}, {1, 1, 0}}},
		{"bucket", "furnace", "", "", "", "bucket 6", "", []tableInputStep{{30, 0, 0}, {1, 0, 0}, {1, 0, 0}, {1, 1, 0}}},
		{"bucket2", "furnace", "", "", "", "bucket 6", "", []tableInputStep{{1, 0, 2}, {1, 1, 2}}},
		{"badfuel2", "furnace", "", "", "", "sand 6", "", []tableInputStep{{1, 0, 2}, {1, 1, 2}}},
		{"full", "smoker", "", "coal 64", "", "coal 4", "", []tableInputStep{{30, 0, 0}, {1, 0, 0}, {1, 1, 0}}},
		{"result", "smoker", "", "", "cooked_beef 5", "", "", []tableInputStep{{2, 1, 0}, {2, 0, 0}, {2, 1, 0}}},
		{"addresult", "furnace", "", "", "glass 7", "glass 5", "", []tableInputStep{{30, 0, 0}, {2, 0, 0}}},
		{"addresult2", "furnace", "", "", "glass 7", "glass 5", "", []tableInputStep{{30, 0, 0}, {2, 1, 0}}},
		{"overflow", "furnace", "", "", "glass 7", "glass 61", "", []tableInputStep{{30, 0, 0}, {2, 0, 0}}},
		{"wrongout", "furnace", "", "", "glass 5", "coal 3", "", []tableInputStep{{30, 0, 0}, {2, 0, 0}, {2, 1, 0}}},
		{"swapout", "furnace", "", "", "glass 5", "coal 3", "", []tableInputStep{{2, 0, 2}, {2, 1, 2}}},
		{"throw", "furnace", "sand 3", "coal 3", "glass 3", "", "", []tableInputStep{{0, 0, 4}, {0, 1, 4}, {1, 0, 4}, {2, 0, 4}, {2, 1, 4}}},
		{"invalid", "furnace", "sand 3", "coal 3", "glass 3", "", "", []tableInputStep{{0, 2, 0}, {1, 3, 0}, {2, 2, 0}, {0, 2, 1}, {0, 12, 2}}},
	}, "e50aa96c0f7b2c6398750d63cdbdd690d551bfd315c4cbcefb6645fd38dbeb52")
}

func TestFurnaceClickLimitsParity(t *testing.T) {
	runFurnaceClicks(t, "ClickLimits", []furnaceClickCase{
		{"creative", "smoker", "beef 3", "coal 3", "cooked_beef 3", "", "", []tableInputStep{{0, 2, 3}, {1, 0, 3}, {2, 1, 3}, {30, 0, 0}, {2, 0, 3}}},
		{"survival", "furnace", "sand 3", "coal 3", "glass 3", "", "", []tableInputStep{{0, 2, 3}, {1, 0, 3}, {2, 1, 3}}},
		{"offhand", "smoker", "beef 3", "coal 3", "cooked_beef 3", "", "", []tableInputStep{{0, 40, 2}, {0, 40, 2}, {1, 40, 2}, {1, 40, 2}, {2, 40, 2}}},
		{"caps", "furnace", "sand[max_stack_size=5] 4", "", "", "sand[max_stack_size=5] 4", "", []tableInputStep{{30, 0, 1}, {30, 0, 0}, {0, 0, 0}, {0, 1, 0}}},
		{"capfuel", "smoker", "", "coal[max_stack_size=6] 2", "", "coal[max_stack_size=6] 5", "", []tableInputStep{{30, 0, 1}, {1, 0, 1}}},
		{"same", "smoker", "beef 3", "coal 3", "", "beef 3", "", []tableInputStep{{0, 0, 2}, {30, 0, 2}, {0, 10, 2}}},
		{"misdrop", "smoker", "beef 3", "coal 3", "cooked_beef 3", "", "", []tableInputStep{{0, 2, 4}, {1, 9, 4}, {2, 5, 4}}},
		{"switchfull", "smoker", "", "coal 3", "", "bucket 4", "", []tableInputStep{{1, 0, 2}, {1, 0, 2}, {1, 0, 2}}},
		{"reject", "furnace", "stone 3", "", "", "sand 2", "", []tableInputStep{{30, 0, 1}, {30, 0, 0}, {1, 0, 0}, {0, 1, 0}}},
		{"invalidheld", "furnace", "stone 3", "", "", "sand 2", "", []tableInputStep{{30, 0, 0}, {1, 2, 0}, {0, 2, 1}, {0, 12, 2}, {1, 2, 3}}},
		{"shiftcursor", "furnace", "sand 4", "coal 4", "glass 4", "sand 2", "", []tableInputStep{{30, 0, 0}, {0, 1, 1}, {1, 0, 1}, {2, 0, 1}}},
		{"badcursor", "furnace", "sand 4", "coal 4", "glass 4", "sand 2", "", []tableInputStep{{30, 0, 0}, {0, 0, 4}, {1, 1, 4}, {2, 1, 4}}},
		{"wrong", "furnace", "dirt 4", "water_bucket", "glass 4", "bucket 1", "", []tableInputStep{{30, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}}},
		{"named", "smoker", "beef[custom_name='Test'] 3", "", "", "beef 3", "", []tableInputStep{{30, 0, 1}, {30, 0, 0}, {0, 1, 0}}},
		{"ingredient", "smoker", "", "", "", "beef[custom_name='Test'] 3", "", []tableInputStep{{30, 0, 1}, {0, 0, 1}}},
		{"equal", "smoker", "beef 3", "", "", "beef 6", "", []tableInputStep{{0, 0, 2}, {0, 0, 2}}},
	}, "e3984d9fbec80fd13f0d7e2960ae5c5c8f75c440376e64b67e362cdb0429b6bd")
}

// Keep observing through both owner queries. The next click must echo
// the last revision sent by this menu, including silent predictions.
func furnaceClickSnapshot(c *bookMenuCapture, label string) string {
	m := c.m
	waitInventoryFrames(m, c.observe)
	inv := m.query(m.client.EntityID, c.observe)
	v := editorBlockTag(m, [3]int32{7, 162, 8}, c.observe)
	storage := fmt.Sprint(inv["Inventory"])
	if gear, _ := inv["equipment"].(map[string]any); gear["offhand"] != nil {
		storage += " " + fmt.Sprint(gear)
	}
	row := fmt.Sprintf("%s %v %v %v | %s | %v", label,
		v["cooking_time_spent"], v["cooking_total_time"], v["Items"], storage, c.seen)
	c.seen = nil
	return row
}

func runFurnaceClicks(t *testing.T, actor string, cases []furnaceClickCase, digest string) {
	t.Helper()
	var reference []string
	runInitiallyFrozen(t, actor, func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		enableInventoryClock(m)
		m.command("gamemode survival")
		var rows []string
		for i, tc := range cases {
			if tc.label == "creative" {
				m.command("gamemode creative")
			} else if i > 0 && cases[i-1].label == "creative" {
				m.command("gamemode survival")
			}
			m.command("clear @s")
			if i > 0 {
				m.command("setblock 7 162 8 air")
			}
			movingBorderReply(t, m.command("setblock 7 162 8 "+tc.kind), "commands.setblock.success")
			for slot, item := range []string{tc.input, tc.fuel, tc.result} {
				if item != "" {
					m.command(fmt.Sprintf("item replace block 7 162 8 container.%d with %s", slot, item))
				}
			}
			m.command("data merge block 7 162 8 {cooking_time_spent:13s,cooking_total_time:42s}")
			if tc.hotbar != "" {
				movingBorderReply(t, m.command("item replace entity @s hotbar.0 with "+tc.hotbar), "commands.item.entity.set.success.single")
			}
			if tc.main != "" {
				movingBorderReply(t, m.command("item replace entity @s inventory.0 with "+tc.main), "commands.item.entity.set.success.single")
			}
			c := openBookMenu(m, 2700+int32(i))
			view := &crafterMenuViewer{peer: m.client, window: c.window}
			snap := func(label string) {
				t.Helper()
				row := furnaceClickSnapshot(c, tc.label+"."+label)
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
			}
			snap("open")
			for j, step := range tc.steps {
				view.sendPredictedClick(t, c.state, step.slot, step.button, step.mode, server.ItemStack{}, false, nil)
				snap(fmt.Sprint(j))
			}
			c.close()
			waitInventoryFrames(m, func(conformance.Packet) {})
		}
		checkHiveRows(t, actor, rows, digest)
		reference = rows
	})
}
