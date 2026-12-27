//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestEquipmentPresenceParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "SelectGear", func(m *entityReachProbe) {
		t := m.t
		m.command("gamemode survival")
		m.command("clear @s")
		var rows []string
		for _, tc := range []struct {
			label, slot, item string
			selectSlot        int16
		}{
			{"empty", "", "", 0},
			{"other", "hotbar.5", "stone 3", 0},
			{"selected", "", "", 5},
			{"again", "", "", 0},
			{"stack", "weapon.mainhand", "stick[custom_name='Twig'] 4", 0},
			{"both", "weapon.offhand", "apple", 0},
			{"worn", "armor.head", "iron_helmet", 0},
			{"different", "", "", 2},
			{"off", "armor.head", "air", 2},
			{"clear", "weapon.offhand", "air", 2},
			{"back", "", "", 5},
			{"creative", "", "", 0},
			{"spectator", "", "", 0},
			{"removed", "weapon.mainhand", "air", 0},
			{"last", "", "", 5},
		} {
			if tc.label == "creative" || tc.label == "spectator" {
				m.command("gamemode " + tc.label)
			}
			var b protocol.Buffer
			b.Short(tc.selectSlot)
			sendChatWirePacket(t, m.client, server.IDPlayHeldChangeSB, b.Bytes())
			noteUseFence(t, m.ctx, m.client, "selected-"+tc.label, func(conformance.Packet) {})
			if tc.slot != "" {
				m.command("item replace entity @s " + tc.slot + " with " + tc.item)
			}
			state := m.query(m.client.EntityID, nil)
			gear := m.witness("if data entity @s equipment")
			hand := m.witness("if data entity @s SelectedItem")
			if gear == m.witness("unless data entity @s equipment") || hand == m.witness("unless data entity @s SelectedItem") {
				t.Fatalf("%s missing or inconsistent command replies", tc.label)
			}
			row := fmt.Sprintf("%s %v %v %v %v %t %t", tc.label, state["SelectedItemSlot"], state["SelectedItem"], state["equipment"], state["Inventory"], gear, hand)
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
		}
		checkHiveRows(t, "selected equipment", rows, "3215b4c2250b4d414d82e4819c617671e29efacc1d92c8cec70ec296d87213f3")
		reference = rows
	})
}
