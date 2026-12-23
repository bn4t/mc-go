//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/internal/server"
)

func TestPlayerGearPickupWireParity(t *testing.T) {
	runEntityReach(t, "GearPickup", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		click := playerPickupClicks(m, v.crafterMenuViewer)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		pumpkin := func(n int32) server.ItemStack { return craftMoveStack("carved_pumpkin", n) }
		helmet := craftMoveStack("iron_helmet", 1)

		// A pumpkin only fits the head slot. An empty slot takes one
		// and neither button adds another to a full armor slot.
		v.put("hotbar.0 with carved_pumpkin 4")
		click(36, 0, pumpkin(4), []event{{36, empty}})
		click(6, 0, empty, []event{{6, pumpkin(4)}}, event{6, empty}, event{-1, pumpkin(4)})
		click(5, 0, empty, nil, event{5, pumpkin(1)}, event{-1, pumpkin(3)})
		click(5, 0, pumpkin(3), nil)
		click(5, 1, pumpkin(3), nil)
		click(36, 0, empty, []event{{36, pumpkin(3)}})
		click(5, 1, pumpkin(1), []event{{5, empty}})
		click(45, 0, empty, []event{{45, pumpkin(1)}})

		// Replacing an occupied helmet requires the entire stack to
		// fit. The offhand accepts the remaining pumpkins normally.
		v.put("armor.head with iron_helmet")
		click(36, 0, pumpkin(3), []event{{36, empty}})
		click(5, 0, pumpkin(3), nil)
		click(5, 1, helmet, []event{{5, pumpkin(1)}}, event{5, helmet}, event{-1, pumpkin(3)})
		click(45, 1, pumpkin(2), nil, event{45, pumpkin(2)})
		click(45, 0, empty, []event{{45, pumpkin(4)}})
		click(45, 1, empty, nil, event{45, pumpkin(2)}, event{-1, pumpkin(2)})
		click(36, 1, pumpkin(1), []event{{36, pumpkin(1)}})
		click(5, 1, empty, nil, event{5, pumpkin(1)}, event{-1, helmet})
		click(45, 1, pumpkin(2), []event{{45, helmet}})
		click(5, 2, pumpkin(2), []event{{5, empty}}, event{5, pumpkin(1)})
		v.stalePlayerPickup(m.t, 45, helmet, map[int32]server.ItemStack{5: pumpkin(1), 36: pumpkin(1), 45: pumpkin(2)})
		v.stalePlayerPickup(m.t, 5, pumpkin(1), map[int32]server.ItemStack{5: helmet, 36: pumpkin(1), 45: pumpkin(2)})

		// A bound wearable resists both replacement and removal.
		v.put("armor.head with carved_pumpkin[enchantments={binding_curse:1}]")
		click(5, 1, pumpkin(1), nil)
		click(36, 0, empty, []event{{36, pumpkin(2)}})
		click(5, 0, empty, nil)
		noteUseCondition(m.t, m.movingBorderDriver, "if data entity @s equipment.head")
		movingBorderReply(m.t, m.command("gamemode creative"), "commands.gamemode.success.self")
		v.sendPredictedClick(m.t, -1, 5, 1, 0, empty, false, nil)
		tag := m.query(m.client.EntityID, nil)
		if equip, _ := tag["equipment"].(map[string]any); equip["head"] != nil {
			m.t.Fatalf("bound head still worn after Creative pickup: %v", equip["head"])
		}
	})
}
