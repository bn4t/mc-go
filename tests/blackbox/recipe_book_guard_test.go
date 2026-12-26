//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRecipeBookPlacementControlsParity(t *testing.T) {
	var reference []string
	runEntityReach(t, "BookControl", func(m *entityReachProbe) {
		prepareBookMenu(m)
		var rows []string
		record := func(label string, inv any, packets []string) {
			row := fmt.Sprintf("%s %v | %v", label, inv, packets)
			if reference != nil && reference[len(rows)] != row {
				m.t.Fatalf("%s\nvanilla %s\nmc-go %s", label, reference[len(rows)], row)
			}
			rows = append(rows, row)
		}
		enableInventoryClock(m)
		m.command("clear @s")
		stick := grantBookDisplay(m, "stick")
		iron := grantBookDisplay(m, "iron_ingot_from_smelting_raw_iron")
		stone := grantBookDisplay(m, "stone_slab_from_stone_stonecutting")
		trim := grantBookDisplay(m, "dune_armor_trim_smithing_template_smithing_trim")
		for i, station := range []string{"player", "crafting_table", "furnace", "blast_furnace", "smoker", "chest", "smithing_table", "stonecutter", "cartography_table", "loom", "anvil"} {
			m.command("gamemode survival @s")
			m.command("clear @s")
			m.command("setblock 7 162 8 air")
			c := &bookMenuCapture{m: m}
			if i != 0 {
				movingBorderReply(m.t, m.command("setblock 7 162 8 "+station), "commands.setblock.success")
				c = openBookMenu(m, 2200+int32(i))
			}
			waitInventoryFrames(m, c.observe)
			c.seen = nil
			send := func(id, display int32, all bool) {
				var p protocol.Buffer
				p.VarInt(id)
				p.VarInt(display)
				p.Bool(all)
				sendChatWirePacket(m.t, m.client, server.IDPlayPlaceRecipeSB, p.Bytes())
			}
			snapshot := func(stage string) {
				waitInventoryFrames(m, c.observe)
				inv := m.query(m.client.EntityID, c.observe)["Inventory"]
				record(station+"."+stage, inv, c.seen)
				c.seen = nil
			}
			id := stick
			if i >= 2 && i <= 4 {
				id = iron
			}
			if station == "smithing_table" {
				id = trim
			}
			if station == "stonecutter" {
				id = stone
			}
			// Wrong windows and out-of-range display IDs precede a valid
			// empty-stock request in each active menu.
			for _, other := range []int32{-1, 0, 1, c.window + 1, 128, 255, 1<<31 - 1} {
				if other != c.window {
					send(other, id, false)
				}
			}
			snapshot("other")
			for _, bad := range []int32{-1, -2, -1 << 31, 1568, 1569, 1<<31 - 1} {
				send(c.window, bad, true)
			}
			snapshot("unknown")
			send(c.window, id, false)
			snapshot("empty")
			m.command("item replace entity @s hotbar.1 with oak_planks 12")
			m.command("item replace entity @s hotbar.2 with raw_iron 9")
			m.command("item replace entity @s hotbar.3 with stone 8")
			waitInventoryFrames(m, c.observe)
			c.seen = nil
			if i <= 4 {
				rec := "stick"
				if i >= 2 {
					rec = "iron_ingot_from_smelting_raw_iron"
				}
				m.command("recipe take @s " + rec)
				send(c.window, id, true)
				snapshot("locked")
				id = grantBookDisplay(m, rec)
			}
			send(c.window, id, false)
			snapshot("single")
			send(c.window, id, true)
			snapshot("all")
			c.close()
			waitInventoryFrames(m, c.observe)
			c.seen = nil
		}
		m.command("clear @s")
		m.command("item replace entity @s hotbar.1 with oak_planks 6")
		c := &bookMenuCapture{m: m}
		for _, mode := range []string{"spectator", "adventure", "creative"} {
			m.command("gamemode " + mode + " @s")
			waitInventoryFrames(m, c.observe)
			c.seen = nil
			c.place(stick, false)
			waitInventoryFrames(m, c.observe)
			inv := m.query(m.client.EntityID, c.observe)["Inventory"]
			record("mode."+mode, inv, c.seen)
			c.seen = nil
		}
		c.close()
		checkHiveRows(m.t, "placement controls", rows, "6bdd4315e35ee611c550ed837fb013a29e4e2ee436c21b587b85cecef2b22f84")
		if reference == nil {
			reference = rows
		}
	})
}
