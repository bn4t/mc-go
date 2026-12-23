//go:build blackbox

package blackbox

import (
	"math"
	"slices"
	"testing"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Negative slot -1 already denotes the cursor. A drop is an ordered
// event too, including between consecutive crafting previews.
const playerDropEvent = -2

func checkPlayerThrow(m *entityReachProbe, player map[string]any, spawn allayPickupItemSpawn, want server.ItemStack) {
	m.t.Helper()
	if spawn.position != [3]float64{.5, -60 + float64(float32(1.62)) - float64(float32(.3)), .5} ||
		math.Abs(spawn.motion[0]) > .023 || spawn.motion[1] < -.003 || spawn.motion[1] > .203 ||
		spawn.motion[2] < -.323 || spawn.motion[2] > -.277 {
		m.t.Fatalf("unexpected throw %+v", spawn)
	}
	tag := m.query(spawn.id, nil)
	name, _ := world.ItemName(want.ID)
	owner, _ := player["UUID"].([]int32)
	thrower, _ := tag["Thrower"].([]int32)
	stack := allayPickupGroundStack(tag)
	if !heldNoteHeadStackIs(stack, "minecraft:"+name, want.Count) || tag["PickupDelay"] != int16(40) || len(owner) != 4 || !slices.Equal(thrower, owner) || tag["Owner"] != nil {
		m.t.Fatalf("expected %d %s thrown by %v, got %v", want.Count, name, owner, tag)
	}
	if want.Ench != "" {
		components, _ := stack["components"].(map[string]any)
		enchantments, _ := components["minecraft:enchantments"].(map[string]any)
		if enchantments["minecraft:binding_curse"] != int32(1) {
			m.t.Fatalf("missing binding curse on dropped pumpkin: %v", stack)
		}
	}
}

func (v playerCraftMover) toss(slot int16, key byte, predictions []crafterCursorEvent, want ...crafterCursorEvent) {
	v.t.Helper()
	v.sendPredictedClick(v.t, v.state, slot, key, 4, server.ItemStack{}, false, predictions)
	v.checkPlayerPickup(v.entityReachProbe, slot, server.ItemStack{}, nil, want...)
}

func TestPlayerThrowWireParity(t *testing.T) {
	runEntityReach(t, "MenuThrow", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		quartz := func(n int32) server.ItemStack { return craftMoveStack("quartz", n) }
		stone := func(n int32) server.ItemStack { return craftMoveStack("stone", n) }
		apple := craftMoveStack("apple", 2)
		click := playerPickupClicks(m, v.crafterMenuViewer)
		m.command("scoreboard objectives add times minecraft.custom:minecraft.drop")
		m.command("scoreboard objectives add thrown minecraft.dropped:minecraft.quartz")
		v.put("hotbar.1 with quartz 5")
		v.toss(37, 0, []event{{37, quartz(4)}}, event{playerDropEvent, quartz(1)})
		v.toss(37, 2, nil, event{playerDropEvent, quartz(4)}, event{37, empty})
		v.toss(37, 1, []event{{37, quartz(1)}}, event{37, empty})
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s thrown matches 5")

		v.put("weapon.offhand with stone 3")
		v.put("hotbar.0 with apple 2")
		click(36, 0, apple, []event{{36, empty}})
		v.toss(45, 0, nil, event{-1, apple})
		v.toss(45, 1, []event{{45, empty}}, event{45, stone(3)}, event{-1, apple})
		click(36, 0, empty, []event{{36, apple}})
		v.sendPredictedClick(m.t, -1, 45, 0, 4, empty, false, nil)
		v.checkPlayerPickup(m, 45, empty, map[int32]server.ItemStack{36: apple, 45: stone(2)}, event{playerDropEvent, stone(1)})
		v.toss(45, 1, nil, event{playerDropEvent, stone(2)}, event{45, empty})
		v.put("armor.head with iron_helmet")
		v.toss(5, 0, nil, event{playerDropEvent, craftMoveStack("iron_helmet", 1)}, event{5, empty})
		v.put("armor.head with carved_pumpkin[enchantments={binding_curse:1}]")
		v.toss(5, 1, nil)
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s times matches 5")
		movingBorderReply(m.t, m.command("gamemode creative"), "commands.gamemode.success.self")
		hat := craftMoveStack("carved_pumpkin", 1)
		hat.Ench = "binding_curse:1"
		v.toss(5, 1, nil, event{playerDropEvent, hat}, event{5, empty})
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s times matches 6")
	})
}

func TestPlayerCraftThrowWireParity(t *testing.T) {
	runEntityReach(t, "ThrowRecipe", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		log := func(n int32) server.ItemStack { return craftMoveStack("oak_log", n) }
		plank := func(n int32) server.ItemStack { return craftMoveStack("oak_planks", n) }
		sticks := craftMoveStack("stick", 4)
		button := craftMoveStack("oak_button", 1)
		click := playerPickupClicks(m, v.crafterMenuViewer)
		place := func(slot int16, args string, it, result server.ItemStack) {
			m.t.Helper()
			v.put("hotbar.0 with " + args)
			click(36, 0, it, []event{{36, empty}})
			click(slot, 0, empty, []event{{slot, it}}, event{0, result})
		}
		m.command("scoreboard objectives add making minecraft.crafted:minecraft.oak_planks")
		m.command("scoreboard objectives add thrown minecraft.dropped:minecraft.oak_planks")
		m.command("scoreboard objectives add times minecraft.custom:minecraft.drop")
		place(1, "oak_log 4", log(4), plank(4))
		v.toss(1, 0, nil, event{0, plank(4)}, event{playerDropEvent, log(1)}, event{1, log(3)})
		v.toss(1, 1, []event{{1, empty}}, event{0, empty}, event{0, empty}, event{playerDropEvent, log(3)})
		noteUseCondition(m.t, m.movingBorderDriver, "unless score @s making matches 0..")

		// The single throw crafts a whole stack but credits only one
		// crafted item. The stack throw exhausts all three remaining logs.
		place(1, "oak_log 4", log(4), plank(4))
		v.toss(0, 0, nil, event{0, plank(4)}, event{playerDropEvent, plank(4)}, event{1, log(3)})
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s making matches 1")
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s thrown matches 4")
		v.toss(0, 1, nil, event{0, plank(4)}, event{playerDropEvent, plank(4)}, event{0, plank(4)}, event{playerDropEvent, plank(4)},
			event{0, empty}, event{playerDropEvent, plank(4)}, event{1, empty})
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s making matches 13")
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s thrown matches 16")
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s times matches 6")

		// Stop before the next recipe, even on a stale click. The
		// remaining plank can be crafted and thrown separately.
		place(1, "oak_planks 2", plank(2), button)
		place(3, "oak_planks 3", plank(3), sticks)
		v.sendPredictedClick(m.t, -1, 0, 1, 4, empty, false, nil)
		v.checkPlayerPickup(m, 0, empty, map[int32]server.ItemStack{0: button, 3: plank(1)},
			event{0, sticks}, event{0, sticks}, event{playerDropEvent, sticks}, event{0, button}, event{0, button}, event{playerDropEvent, sticks})
		v.toss(0, 1, nil, event{0, empty}, event{playerDropEvent, button}, event{3, empty})
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s times matches 9")
	})
}

// The stock 26.2 client predicts only the first craft of a repeated
// throw. Its next click uses the revision after the ingredient correction.
func TestStockPlayerThrowWireParity(t *testing.T) {
	runEntityReach(t, "StockThrow", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		log := func(n int32) server.ItemStack { return craftMoveStack("oak_log", n) }
		planks := craftMoveStack("oak_planks", 4)
		quartz := func(n int32) server.ItemStack { return craftMoveStack("quartz", n) }
		v.put("hotbar.0 with oak_log 4")
		v.put("hotbar.1 with quartz 5")
		v.swap(1, 0, empty, []event{{1, log(4)}, {36, empty}}, event{0, planks})
		noteUseCondition(m.t, m.movingBorderDriver, "if entity @s[advancements={minecraft:recipes/misc/stick=false}]")
		v.toss(0, 0, []event{{0, empty}, {1, log(3)}},
			event{0, planks}, event{playerDropEvent, planks}, event{0, planks})
		v.toss(0, 1, []event{{0, empty}, {1, log(2)}},
			event{0, planks}, event{playerDropEvent, planks},
			event{0, planks}, event{playerDropEvent, planks},
			event{0, empty}, event{playerDropEvent, planks}, event{1, empty})
		v.toss(37, 0, []event{{37, quartz(4)}}, event{playerDropEvent, quartz(1)})
		v.stalePlayerPickup(m.t, 9, empty, map[int32]server.ItemStack{37: quartz(4)})
		noteUseCondition(m.t, m.movingBorderDriver, "if entity @s[advancements={minecraft:recipes/misc/stick=false}]")

		// Force an inventory change with a diamond still in the grid,
		// then acquire one in a real inventory slot as a positive control.
		v.put("player.crafting.3 with diamond")
		v.put("weapon.offhand with oak_planks 4")
		noteUseCondition(m.t, m.movingBorderDriver, "if entity @s[advancements={minecraft:recipes/misc/stick={has_planks=true},minecraft:story/mine_diamond=false}]")
		v.put("inventory.0 with diamond")
		noteUseCondition(m.t, m.movingBorderDriver, "if entity @s[advancements={minecraft:story/mine_diamond=true}]")
	})
}
