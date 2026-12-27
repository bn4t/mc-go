//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestHopperPowerPlacementParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "PlacePower", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		enableInventoryClock(m)
		pos := [3]int32{7, 162, 8}
		for i, tc := range []struct {
			name, facing string
			hit          [3]int32
			face         int32
			cursor       [3]float32
			power        bool
		}{
			{"floor", "down", [3]int32{7, 161, 8}, 1, [3]float32{.5, 1, .5}, false},
			{"floor-on", "down", [3]int32{7, 161, 8}, 1, [3]float32{.5, 1, .5}, true},
			{"wall-on", "north", [3]int32{7, 162, 7}, 3, [3]float32{.5, .5, 1}, true},
			{"wall", "north", [3]int32{7, 162, 7}, 3, [3]float32{.5, .5, 1}, false},
		} {
			if i > 0 {
				movingBorderReply(t, m.command("setblock 7 162 8 air"), "commands.setblock.success")
			}
			m.command("setblock 7 162 7 stone")
			power := "air"
			if tc.power {
				power = "redstone_block"
			}
			m.command("setblock 8 162 8 " + power)
			noteUseCondition(t, m.movingBorderDriver, "if block 7 162 8 air if block 8 162 8 "+power+" if block 7 162 7 stone")
			m.command("clear @s")
			m.command("item replace entity @s weapon.mainhand with hopper 2")
			held := func(want int32) {
				v := m.query(m.client.EntityID, nil)
				list, ok := v["Inventory"].(nbt.List)
				if !ok || len(list.Items) != 1 || v["SelectedItemSlot"] != int32(0) {
					t.Fatalf("%s inventory %v", tc.name, list)
				}
				item := list.Items[0].(map[string]any)
				if item["Slot"] != int8(0) || item["id"] != "minecraft:hopper" || item["count"] != want {
					t.Fatalf("%s wanted %d held hoppers, got %v", tc.name, want, item)
				}
			}
			waitInventoryFrames(m, func(conformance.Packet) {})
			held(2)
			var changes []world.Block
			seen := func(p conformance.Packet) { changes = appendNoteUseUpdate(t, changes, p, pos) }
			sendHeldNoteHeadUse(t, m.ctx, m.client, tc.hit, tc.face, tc.cursor, int32(i+1200), seen)
			waitInventoryFrames(m, seen)
			held(1)
			v := editorBlockTag(m, pos, nil)
			if !m.witness("if block 7 162 8 hopper[facing=" + tc.facing + "]") {
				t.Fatalf("%s missing placement", tc.name)
			}
			enabled := m.witness("if block 7 162 8 hopper[enabled=true]")
			row := fmt.Sprintf("%s %t %v %v", tc.name, enabled, v["TransferCooldown"], changes)
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
		}
		checkHiveRows(t, "placed hopper power", rows, "45b671af6ff2e93848dda44fef98821c7efedab006a55590ed4d776c4348cf5b")
		reference = rows
	})
}
