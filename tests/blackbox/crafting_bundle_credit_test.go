//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

func TestTableBundleResultParity(t *testing.T) { checkCraftBundle(t, true, "PackBench") }
func TestGridBundleResultParity(t *testing.T)  { checkCraftBundle(t, false, "PackGrid") }

func TestTableBundleDyeParity(t *testing.T) { checkDyeBundle(t, true, "DyeBench") }
func TestGridBundleDyeParity(t *testing.T)  { checkDyeBundle(t, false, "DyeGrid") }

// Both grids use the same frame clock. Compare inventory order, repeated
// previews, full resyncs, cursor patches and the crafted-statistic delta.
type bundleCraftTrace struct {
	playerCraftMover
	table   bool
	offset  int16
	capture *bookMenuCapture
	product int32
	rows    []string
}

func runBundleCraft(t *testing.T, table bool, actor, digest string, play func(*bundleCraftTrace)) {
	var reference []string
	runEntityReach(t, actor, func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		var off int16
		if table {
			off = 1
			prepareBookMenu(m)
			movingBorderReply(t, m.command("setblock 7 162 8 crafting_table"), "commands.setblock.success")
		} else {
			movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
		}
		v := playerCraftMover{m, &crafterMenuViewer{peer: m.client, state: 1}}

		trace := &bundleCraftTrace{playerCraftMover: v, table: table, offset: off}
		play(trace)
		if reference != nil {
			if len(reference) != len(trace.rows) {
				t.Fatalf("%s steps: got %d want %d", actor, len(trace.rows), len(reference))
			}
			for i, row := range trace.rows {
				if row != reference[i] {
					t.Fatalf("step %d got %s want %s", i, row, reference[i])
				}
			}
		}
		checkHiveRows(t, actor, trace.rows, digest)
		reference = trace.rows
	})
}

func (v *bundleCraftTrace) open(product string, place bool) {
	m := v.entityReachProbe
	v.product = craftMoveStack(product, 1).ID
	c := &bookMenuCapture{m: m, window: 0, state: v.state, firstState: -1}
	if v.table {
		var display int32
		if place {
			display = grantBookDisplay(m, product)
		}
		c = openBookMenu(m, 3742)
		waitInventoryFrames(m, c.observe)
		c.seen = nil
		if place {
			c.place(display, true)
		}
		v.window = c.window
	}
	v.capture = c
}

func (v *bundleCraftTrace) snap(label string) {
	m, c := v.entityReachProbe, v.capture
	waitInventoryFrames(m, c.observe)
	inv := m.query(m.client.EntityID, c.observe)["Inventory"]
	var credit int32
	for _, stat := range giveAwardStats(m.t, m.client, label, c.observe) {
		if stat.cat == 1 && stat.id == v.product {
			credit = stat.val
		}
	}
	v.rows = append(v.rows, fmt.Sprintf("%s credit=%d %v | %v", label, credit, inv, c.seen))
	c.seen = nil
}

func (v *bundleCraftTrace) click(slot int16, button byte, stale bool) {
	st := v.capture.state
	if stale {
		st--
	}
	v.sendPredictedClick(v.t, st, slot, button, 0, server.ItemStack{}, false, nil)
	v.snap(fmt.Sprintf("%d-%d-%t", slot, button, stale))
}

// Exercise the same result with zero through five units free, two
// outputs' worth of room, and an empty bundle.
func checkCraftBundle(t *testing.T, table bool, actor string) {
	digest := "908cf3a14829909187358f9ac097f1c615e6e4f02ad2754b7c355e45c3f7e885"
	if table {
		digest = "de8b819d2924692ea586613b838242fed29cf53a77cf562918206a2c24242c7a"
	}

	runBundleCraft(t, table, actor, digest, func(v *bundleCraftTrace) {
		v.put("hotbar.0 with oak_log 14")
		for i, qty := range []int{64, 63, 62, 61, 60, 59, 56, 0} {
			item := "bundle"
			if qty != 0 {
				item += fmt.Sprintf(`[bundle_contents=[{id:"minecraft:quartz",count:%d}]]`, qty)
			}
			v.put(fmt.Sprintf("hotbar.%d with %s", i+1, item))
		}

		v.open("oak_planks", true)
		click, off := v.click, v.offset
		if !table {
			click(36, 0, false)
			click(1, 0, false)
		} else {
			v.snap("grid")
		}
		// A stale click with room for only two must refuse the take. The
		// stale click with room for five must still store all four planks.
		for i := int16(0); i < 8; i++ {
			slot := 37 + off + i
			click(slot, 0, false)
			click(0, 0, i == 2 || i == 5)
			click(0, 1, false)
			if i == 6 {
				click(0, 0, false)
			}
			click(slot, 0, false)
		}
		// A partially filled bundle exchanges its remaining space against
		// the grid. Extract into an adjacent empty cell and take it back.
		for _, slot := range []int16{39 + off, 44 + off} {
			click(slot, 0, false)
			click(1, 0, false)
			click(2, 1, false)
			click(2, 0, false)
			click(1, 1, false)
			click(slot, 0, false)
		}
	})
}

func checkDyeBundle(t *testing.T, table bool, actor string) {
	digest := "62b4d7c20f9b2a01153175882a25f16eb580474f536865441d4d1d89af3f1eae"
	if table {
		digest = "78d9a4227c13603213e91d645c6c5da317b2fe304414e13affb92acdd5b65a87"
	}
	runBundleCraft(t, table, actor, digest, func(v *bundleCraftTrace) {
		for i, item := range []string{
			"bundle", "oak_log 8", "shulker_box", "red_dye 2", "bundle",
			`bundle[bundle_contents=[{id:"minecraft:quartz",count:62}]]`,
			`bundle[bundle_contents=[{id:"minecraft:quartz",count:10}]]`,
		} {
			v.put(fmt.Sprintf("hotbar.%d with %s", i, item))
		}
		v.open("red_bundle", false)
		h := int16(36) + v.offset
		for _, step := range []struct {
			slot   int16
			button byte
			stale  bool
		}{
			// Insert the logs, withdraw and replace them with old revisions.
			{h, 0, false}, {1, 0, false}, {h + 1, 0, false}, {1, 0, false}, {1, 1, true}, {1, 0, true},
			// A shulker cannot go inside. Dye the filled bundle instead.
			{h + 2, 0, false}, {1, 0, false}, {h + 2, 0, false}, {h + 3, 0, false}, {2, 0, false},
			// Two units of space cannot hold the nested output. An empty
			// bundle accepts it, preserving all eight logs inside the red one.
			{h + 5, 0, false}, {0, 0, true}, {h + 5, 0, false}, {h + 4, 0, false}, {0, 0, false}, {h + 4, 0, false},
			// A second red bundle keeps ten quartz. Take it on the cursor.
			{h + 6, 0, false}, {1, 0, false}, {0, 1, false}, {0, 0, false}, {h + 7, 0, false},
		} {
			v.click(step.slot, step.button, step.stale)
		}
	})
}
