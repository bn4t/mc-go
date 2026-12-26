//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestTableResultMovesParity(t *testing.T) {
	runTableMoves(t, "BenchTake", []tableMoveCase{
		{name: "shelf", items: "hotbar.6 crafting_table,hotbar.7 stick 4,hotbar.8 oak_planks 6"},
		{name: "client", items: "hotbar.6 crafting_table,hotbar.7 stick 4,hotbar.8 oak_planks 6"},
		{name: "wrong", items: "hotbar.6 crafting_table,hotbar.7 stick 4,hotbar.8 oak_planks 6"},
		{name: "repeat", input: "stripped_oak_log 18"},
		{name: "merge", input: "stripped_oak_log 18", items: "inventory.1 oak_shelf 45,hotbar.7 oak_shelf 61"},
		{name: "reverse", input: "stripped_oak_log 18", items: "inventory.1 oak_shelf 45,hotbar.7 oak_shelf 61", button: 1},
		{name: "stick", recipe: "stick", input: "oak_planks 2"},
		{name: "several", recipe: "stick", input: "oak_planks 8"},
		{name: "log", recipe: "oak_planks", input: "oak_log 3"},
		{name: "pick", action: "pickup"},
		{name: "right", action: "pickup", button: 1},
		{name: "stale", input: "stripped_oak_log 12"},
		{name: "handle", action: "pickup", input: "stripped_oak_log 12"},
		{name: "swap", action: "swap", button: 3},
		{name: "throw", action: "throw"},
		{name: "allthrow", action: "throw", button: 1, input: "stripped_oak_log 12"},
		{name: "grid", slot: 2},
		{name: "bag", items: "inventory.2 quartz 3", slot: 12},
		{name: "hot", items: "hotbar.3 quartz 3", slot: 40},
		{name: "ingredients", items: "hotbar.3 stripped_oak_log 5", slot: 40},
		{name: "main", items: "inventory.2 stripped_oak_log 5", slot: 12},
	}, "7831a9d1e29eaf9153873c5804595c524a31e4c23cc9d07969b1cb0ffdc9fa6e")
}

func TestTableResultSpaceParity(t *testing.T) {
	runTableMoves(t, "BenchSpace", []tableMoveCase{
		{name: "filled", full: true},
		{name: "spill", full: true, items: "hotbar.8 oak_shelf 62"},
		{name: "partial", full: true, items: "inventory.4 oak_shelf 62"},
		{name: "hot-full", full: true, slot: 40},
		{name: "bag-full", full: true, slot: 12},
		{name: "occupied", action: "swap", button: 2, items: "hotbar.2 quartz 2"},
		{name: "swapfull", full: true, action: "swap", button: 2},
		{name: "off", action: "swap", button: 40},
		{name: "offused", full: true, action: "swap", button: 40, items: "weapon.offhand quartz"},
		{name: "empty"},
		{name: "brim", full: true, action: "swap", button: 3, items: "hotbar.3 oak_shelf 60"},
		{name: "selected", items: "weapon.offhand oak_shelf 47", input: "stripped_oak_log 7"},
		{name: "stack", action: "swap", button: 3, items: "hotbar.3 oak_shelf 40"},
		{name: "hand", cursor: "oak_shelf 60", action: "pickup"},
		{name: "incompatible", cursor: "quartz 3", action: "pickup"},
		{name: "cursor", cursor: "quartz 3"},
		{name: "held", cursor: "quartz 3", action: "throw"},
		{name: "last", slot: 40, items: "hotbar.3 stripped_oak_log 64", input: "stripped_oak_log 18"},
		{name: "remainder", recipe: "honey_block", input: "honey_bottle 8"},
		{name: "stew", recipe: "mushroom_stew", input: "brown_mushroom 2", items: "hotbar.1 red_mushroom 2,hotbar.2 bowl 2"},
		{name: "cake", recipe: "cake", input: "milk_bucket", items: "hotbar.1 milk_bucket,hotbar.2 milk_bucket,hotbar.3 egg,hotbar.4 sugar 2,hotbar.5 wheat 3"},
	}, "f9880623b21b22b3e5f3db6959f67de6899f35fb47bac65d68bc64fcdb9ec5fb")
}

type tableMoveCase struct {
	name, recipe, input, items, cursor, action string
	full                                       bool
	slot                                       int16
	button                                     byte
}

// A client prediction can leave a duplicate stack visible even when the
// server inventory is correct. Check both views and the crafted count.
func runTableMoves(t *testing.T, actor string, cases []tableMoveCase, digest string) {
	t.Helper()
	var reference []string
	runEntityReach(t, actor, func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		enableInventoryClock(m)
		movingBorderReply(t, m.command("setblock 7 162 8 crafting_table"), "commands.setblock.success")
		var rows []string
		for i, tc := range cases {
			m.command("clear @s")
			if tc.full {
				m.command("give @s cobblestone 2304")
			}
			m.command("kill @e[type=item]")
			put := func(dst, it string) {
				movingBorderReply(t, m.command("item replace entity @s "+dst+" with "+it), "commands.item.entity.set.success.single")
			}
			if tc.recipe == "" {
				tc.recipe = "oak_shelf"
			}
			if tc.input == "" {
				tc.input = "stripped_oak_log 6"
				if tc.full {
					tc.input = "stripped_oak_log 7"
				}
			}
			if tc.items != "" {
				for _, pair := range strings.Split(tc.items, ",") {
					dst, it, _ := strings.Cut(pair, " ")
					put(dst, it)
				}
			}
			if tc.cursor != "" {
				put("hotbar.5", tc.cursor)
			}
			display := grantBookDisplay(m, tc.recipe)
			put("hotbar.0", tc.input)
			c := openBookMenu(m, int32(2511+i))
			waitInventoryFrames(m, c.observe)
			c.seen = nil
			if tc.name != "empty" {
				c.place(display, true)
			}
			drops := newMenuDropProbe()
			observe := func(p conformance.Packet) {
				c.observe(p)
				if p.ID == server.IDPlaySpawnEntity || p.ID == server.IDPlayEntityMetadata {
					drops.fold([]usePkt{{p.ID, p.Data}})
				}
			}
			snapshot := func(label string) {
				waitInventoryFrames(m, observe)
				state := m.query(m.client.EntityID, observe)
				equip, _ := state["equipment"].(map[string]any)
				var stats []string
				for _, stat := range giveAwardStats(t, m.client, label, observe) {
					if stat.cat == 1 || stat.cat == 5 {
						stats = append(stats, fmt.Sprintf("%d/%d/%d", stat.cat, stat.id, stat.val))
					}
				}
				slices.Sort(stats)
				row := fmt.Sprintf("%s.%s %v off=%v stats=%v drops=%s | %v", tc.name, label, state["Inventory"], equip["offhand"], stats, drops.snapshot(), c.seen)
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("%s %s got %s want %s", tc.name, label, row, reference[len(rows)])
				}
				rows = append(rows, row)
				c.seen = nil
			}
			snapshot("grid")
			view := &crafterMenuViewer{peer: m.client, window: c.window}
			empty := server.ItemStack{}
			if tc.cursor != "" {
				view.sendPredictedClick(t, c.state, 42, 0, 0, empty, false, nil)
				snapshot("load")
			}
			var pred []crafterCursorEvent
			if tc.name == "client" || tc.name == "wrong" {
				// The six stripped logs occupy the two outside rows. The shelf
				// lands immediately before the three occupied hotbar cells.
				for _, pos := range []int16{0, 1, 2, 3, 7, 8, 9} {
					pred = append(pred, crafterCursorEvent{pos, empty})
				}
				dst := int16(42)
				if tc.name == "wrong" {
					dst = 37
				}
				pred = append(pred, crafterCursorEvent{dst, craftMoveStack("oak_shelf", 6)})
			}
			state := c.state
			if tc.name == "stale" {
				state--
			}
			mode, ok := map[string]int32{"pickup": 0, "": 1, "swap": 2, "throw": 4}[tc.action]
			if !ok {
				t.Fatal(tc.action)
			}
			view.sendPredictedClick(t, state, tc.slot, tc.button, mode, empty, false, pred)
			snapshot("click")
			if tc.name == "handle" {
				view.sendPredictedClick(t, c.state, 0, 0, 0, empty, false, nil)
				snapshot("second")
			}
			c.close()
			waitInventoryFrames(m, func(conformance.Packet) {})
		}
		checkHiveRows(t, actor, rows, digest)
		reference = rows
	})
}
