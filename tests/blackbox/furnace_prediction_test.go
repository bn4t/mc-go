//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestFurnacePredictionParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "GuessBake", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		enableInventoryClock(m)
		m.command("gamemode survival")
		var rows []string
		empty := server.ItemStack{}
		stack := func(n string, c int32) server.ItemStack { return server.ItemStack{ID: world.ItemIDs[n], Count: c} }
		ore := stack("raw_iron", 3)
		ingot := stack("iron_ingot", 4)
		coal := stack("coal", 2)
		bad := stack("dirt", 1)
		type predicted = []crafterCursorEvent
		for i, tc := range []struct {
			label       string
			slot        int16
			button      byte
			mode        int32
			stale       bool
			cursor      server.ItemStack
			predictions predicted
		}{
			{"input", 30, 0, 1, false, empty, predicted{{0, ore}, {30, empty}}},
			{"fuel", 31, 0, 1, false, empty, predicted{{1, coal}, {31, empty}}},
			{"output", 2, 0, 1, false, empty, predicted{{2, empty}, {38, ingot}}},
			{"one", 30, 0, 1, false, empty, predicted{{30, empty}}},
			{"extra", 30, 0, 1, false, bad, predicted{{0, ore}, {30, empty}, {31, empty}}},
			{"mismatch", 2, 0, 1, false, ingot, predicted{{2, ore}, {38, bad}}},
			{"idle", 0, 0, 0, false, bad, predicted{{0, coal}, {2, bad}}},
			{"pick", 30, 0, 0, false, ore, predicted{{30, empty}}},
			{"take", 2, 0, 0, false, ingot, predicted{{2, empty}}},
			{"takehalf", 2, 1, 0, false, stack("iron_ingot", 2), predicted{{2, stack("iron_ingot", 2)}}},
			{"swap", 0, 0, 2, false, empty, predicted{{0, ore}, {30, empty}}},
			{"wrong", 1, 0, 2, false, empty, predicted{{1, ore}, {30, empty}}},
			{"throw", 31, 0, 4, false, empty, predicted{{31, stack("coal", 1)}}},
			{"staleore", 30, 0, 1, true, empty, predicted{{0, ore}, {30, empty}}},
			{"stalefuel", 31, 0, 1, true, empty, nil},
			{"staleout", 2, 1, 0, true, empty, nil},
			{"staleswap", 0, 0, 2, true, empty, nil},
			{"staleempty", 1, 0, 0, true, bad, nil},
			{"stalespec", 2, 0, 1, false, empty, nil},
		} {
			m.command("clear @s")
			if i > 0 {
				m.command("setblock 7 162 8 air")
			}
			movingBorderReply(t, m.command(`setblock 7 162 8 blast_furnace{lit_time_remaining:11s,lit_total_time:90s,cooking_time_spent:15s,cooking_total_time:42s,Items:[{Slot:2b,id:"minecraft:iron_ingot",count:4}]}`), "commands.setblock.success")
			m.command("item replace entity @s hotbar.0 with raw_iron 3")
			m.command("item replace entity @s hotbar.1 with coal 2")
			c := openBookMenu(m, int32(2900+i))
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
			state := c.state
			if tc.stale {
				state--
			}
			if tc.label == "stalespec" {
				m.command("gamemode spectator")
			}
			view.sendPredictedClick(t, state, tc.slot, tc.button, tc.mode, tc.cursor, false, tc.predictions)
			snap("click")
			c.close()
			waitInventoryFrames(m, func(conformance.Packet) {})
		}
		checkHiveRows(t, "furnace predictions", rows, "a4e8e02fd521a048991771553369b54eb0c3b310a5e5764f17601fbac773a376")
		reference = rows
	})
}
