//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

func TestPlayerStorageQuickMoveWireParity(t *testing.T) {
	runEntityReach(t, "QuickStore", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		click := playerPickupClicks(m, v.crafterMenuViewer)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		plank := func(n int32) server.ItemStack { return craftMoveStack("oak_planks", n) }
		log := craftMoveStack("oak_log", 1)
		// The result's reverse scan prefers the hotbar merge. Moving
		// the main stack normally then uses the remaining room first.
		v.put("hotbar.0 with oak_log")
		click(36, 0, log, []event{{36, empty}})
		click(1, 0, empty, []event{{1, log}}, event{0, plank(4)})
		v.put("inventory.4 with oak_planks 52")
		v.put("hotbar.4 with oak_planks 52")
		v.move(0, 0, empty, nil, event{0, empty}, event{1, empty}, event{40, plank(56)})
		v.move(13, 0, empty, nil, event{13, empty}, event{36, plank(44)}, event{40, plank(64)})
		v.move(40, 1, empty, nil, event{9, plank(64)}, event{40, empty})
		v.move(36, 2, empty, nil)
		slots := map[int32]server.ItemStack{9: plank(64), 10: plank(44)}
		v.staleMove(36, slots)

		// Empty equipment slots take precedence. Occupied ones cause
		// a normal storage transfer. Unequipping starts at slot nine.
		diamond := craftMoveStack("diamond_chestplate", 1)
		iron := craftMoveStack("iron_chestplate", 1)
		shield := craftMoveStack("shield", 1)
		pumpkin := func(n int32) server.ItemStack { return craftMoveStack("carved_pumpkin", n) }
		v.put("hotbar.3 with diamond_chestplate")
		v.move(39, 0, empty, nil, event{6, diamond}, event{39, empty})
		v.put("hotbar.5 with iron_chestplate")
		v.move(41, 1, empty, nil, event{11, iron}, event{41, empty})
		v.move(6, 0, empty, nil, event{6, empty}, event{12, diamond})
		v.put("hotbar.7 with shield")
		v.move(43, 0, empty, nil, event{43, empty}, event{45, shield})
		v.move(45, 0, empty, nil, event{13, shield}, event{45, empty})
		v.put("hotbar.7 with carved_pumpkin 4")
		v.move(43, 0, empty, nil, event{5, pumpkin(1)}, event{14, pumpkin(3)}, event{43, empty})
		v.move(5, 0, empty, nil, event{5, empty}, event{14, pumpkin(4)})
		v.put("hotbar.8 with stone 4")
		stone := craftMoveStack("stone", 4)
		v.move(44, 0, empty, []event{{44, empty}, {15, stone}})
		v.move(44, 1, empty, nil)
		slots[11], slots[12], slots[13], slots[14], slots[15] = iron, diamond, shield, pumpkin(4), stone
		v.staleMove(44, slots)

		// Survival cannot remove bound armor. A Creative move can
		// transfer it to the first free main inventory cell.
		v.put("armor.head with carved_pumpkin[enchantments={binding_curse:1}]")
		v.move(5, 0, empty, nil)
		noteUseCondition(m.t, m.movingBorderDriver, "if data entity @s equipment.head")
		movingBorderReply(m.t, m.command("gamemode creative"), "commands.gamemode.success.self")
		v.sendPredictedClick(m.t, -1, 5, 0, 1, empty, false, nil)
		tag := m.query(m.client.EntityID, nil)
		if equip, _ := tag["equipment"].(map[string]any); equip["head"] != nil {
			m.t.Fatalf("bound head still worn after Creative transfer: %v", equip["head"])
		}
		noteUseCondition(m.t, m.movingBorderDriver, "if items entity @s inventory.7 carved_pumpkin")
	})
}

func TestPlayerStorageQuickMoveOverflowParity(t *testing.T) {
	runEntityReach(t, "QuickFull", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		stone := craftMoveStack("stone", 64)
		quartz := func(n int32) server.ItemStack { return craftMoveStack("quartz", n) }
		slots := map[int32]server.ItemStack{}
		for i := int32(9); i <= 44; i++ {
			name := fmt.Sprintf("inventory.%d", i-9)
			if i >= 36 {
				name = fmt.Sprintf("hotbar.%d", i-36)
			}
			v.put(name + " with stone 64")
			slots[i] = stone
		}
		v.put("inventory.3 with quartz 50")
		v.put("hotbar.7 with quartz 50")
		v.move(12, 0, empty, nil, event{12, quartz(36)}, event{43, quartz(64)})
		v.move(12, 0, empty, nil)
		v.move(43, 1, empty, nil, event{12, quartz(64)}, event{43, quartz(36)})
		slots[12], slots[43] = quartz(64), quartz(36)
		v.staleMove(43, slots)
		noteUseCondition(m.t, m.movingBorderDriver, "unless entity @e[type=item]")
	})
}
