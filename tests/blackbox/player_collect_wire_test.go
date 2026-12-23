//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/internal/server"
)

func TestPlayerCollectWireParity(t *testing.T) {
	runEntityReach(t, "CollectPredict", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		plank := func(n int32) server.ItemStack { return craftMoveStack("oak_planks", n) }
		log := func(n int32) server.ItemStack { return craftMoveStack("oak_log", n) }
		button := craftMoveStack("oak_button", 1)
		sticks := craftMoveStack("stick", 4)
		click := playerPickupClicks(m, v.crafterMenuViewer)
		collect := func(slot int16, key byte, cursor server.ItemStack, predictions []event, want ...event) {
			m.t.Helper()
			v.sendPredictedClick(m.t, v.state, slot, key, 6, cursor, false, predictions)
			v.checkPlayerPickup(m, slot, empty, nil, want...)
		}
		place := func(slot int16, args string, it, result server.ItemStack) {
			m.t.Helper()
			v.put("hotbar.0 with " + args)
			click(36, 0, it, []event{{36, empty}})
			click(slot, 0, empty, []event{{slot, it}}, event{0, result})
		}
		place(1, "oak_planks 3", plank(3), button)
		place(3, "oak_planks 4", plank(4), sticks)
		v.put("hotbar.0 with oak_planks 6")
		v.put("inventory.2 with oak_planks 64")
		v.put("hotbar.5 with oak_planks 50")
		v.put("weapon.offhand with oak_planks 3")
		click(36, 0, plank(6), []event{{36, empty}})
		collect(11, 0, empty, nil, event{-1, plank(6)})
		// Full stacks wait until all partial stacks have been visited.
		// Each emptied input produces two previews before the corrections.
		collect(36, 0, empty, nil, event{0, button}, event{0, button}, event{0, empty}, event{0, empty},
			event{1, empty}, event{3, empty}, event{41, empty}, event{45, plank(2)}, event{-1, plank(64)})
		click(36, 0, empty, []event{{36, plank(64)}})
		click(45, 0, plank(2), []event{{45, empty}})
		collect(9, 1, plank(64), []event{{36, plank(2)}})
		click(45, 0, empty, []event{{45, plank(64)}})
		collect(37, 1, empty, nil)

		// The four-plank result must stay in the grid. Filling the cursor
		// from a partial ingredient gives only one preview.
		place(2, "oak_log 3", log(3), plank(4))
		v.put("hotbar.0 with oak_planks 5")
		click(36, 0, plank(5), []event{{36, empty}})
		collect(36, 0, empty, nil, event{11, plank(5)}, event{-1, plank(64)})
		click(40, 0, empty, []event{{40, plank(64)}})
		v.put("hotbar.0 with oak_log 62")
		click(36, 0, log(62), []event{{36, empty}})
		collect(36, 0, log(64), []event{{2, log(1)}}, event{0, plank(4)})
		click(36, 0, empty, []event{{36, log(64)}})
		v.put("hotbar.0 with oak_log 3")
		click(36, 0, log(3), []event{{36, empty}})
		v.sendPredictedClick(m.t, -1, 36, 0, 6, empty, false, nil)
		v.checkPlayerPickup(m, 36, log(4), map[int32]server.ItemStack{11: plank(5), 40: plank(64), 45: plank(64)}, event{0, empty}, event{0, empty})
		click(36, 0, empty, []event{{36, log(4)}})

		// The reverse scan still corrects slots in menu order.
		pumpkin := func(n int32) server.ItemStack { return craftMoveStack("carved_pumpkin", n) }
		v.put("armor.head with carved_pumpkin")
		v.put("weapon.offhand with carved_pumpkin 2")
		v.put("hotbar.0 with carved_pumpkin 3")
		click(36, 0, pumpkin(3), []event{{36, empty}})
		collect(36, 1, empty, nil, event{5, empty}, event{45, empty}, event{-1, pumpkin(6)})
		v.stalePlayerPickup(m.t, 36, empty, map[int32]server.ItemStack{11: plank(5), 36: pumpkin(6), 40: plank(64)})
	})
}

func TestPlayerCloneWireParity(t *testing.T) {
	runEntityReach(t, "ClonePredict", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		dirt := craftMoveStack("dirt", 3)
		full := craftMoveStack("dirt", 64)
		logs := craftMoveStack("oak_log", 3)
		planks := craftMoveStack("oak_planks", 4)
		copyPlanks := craftMoveStack("oak_planks", 64)
		click := playerPickupClicks(m, v.crafterMenuViewer)
		clone := func(slot int16, key byte, cursor server.ItemStack, predictions []event, want ...event) {
			m.t.Helper()
			v.sendPredictedClick(m.t, v.state, slot, key, 3, cursor, false, predictions)
			v.checkPlayerPickup(m, slot, empty, nil, want...)
		}
		v.put("hotbar.3 with dirt 3")
		clone(39, 2, full, []event{{39, empty}}, event{39, dirt}, event{-1, empty})
		movingBorderReply(m.t, m.command("gamemode creative"), "commands.gamemode.success.self")
		clone(39, 2, empty, nil, event{-1, full})
		clone(37, 2, empty, nil, event{-1, full})
		click(40, 0, empty, []event{{40, full}})
		clone(39, 0, full, nil)
		click(41, 0, empty, []event{{41, full}})
		clone(39, 1, full, nil)
		click(42, 0, empty, []event{{42, full}})

		// A clone can use the preview without consuming the recipe.
		m.command("scoreboard objectives add making minecraft.crafted:minecraft.oak_planks")
		v.put("hotbar.0 with oak_log 3")
		click(36, 0, logs, []event{{36, empty}})
		click(1, 0, empty, []event{{1, logs}}, event{0, planks})
		clone(0, 2, empty, nil, event{-1, copyPlanks})
		clone(1, 2, copyPlanks, nil)
		click(43, 0, empty, []event{{43, copyPlanks}})
		v.sendPredictedClick(m.t, -1, 1, 2, 3, empty, false, nil)
		v.checkPlayerPickup(m, 1, craftMoveStack("oak_log", 64), map[int32]server.ItemStack{0: planks, 1: logs, 39: dirt, 40: full, 41: full, 42: full, 43: copyPlanks})
		noteUseCondition(m.t, m.movingBorderDriver, "unless score @s making matches 0..")
	})
}
