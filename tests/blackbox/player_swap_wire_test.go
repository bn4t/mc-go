//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func (v playerCraftMover) swap(slot int16, key byte, cursor server.ItemStack, predictions []crafterCursorEvent, want ...crafterCursorEvent) {
	v.t.Helper()
	v.sendPredictedClick(v.t, v.state, slot, key, 2, cursor, false, predictions)
	v.checkPlayerPickup(v.entityReachProbe, slot, server.ItemStack{}, nil, want...)
}

func TestPlayerSwapWireParity(t *testing.T) {
	runEntityReach(t, "SwapKeys", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		click := playerPickupClicks(m, v.crafterMenuViewer)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		pumpkin := func(n int32) server.ItemStack { return craftMoveStack("carved_pumpkin", n) }
		helmet := craftMoveStack("iron_helmet", 1)
		// A larger stack equips one item. With a helmet in the way
		// the displaced helmet goes into the first free hotbar cell.
		v.put("hotbar.0 with carved_pumpkin 4")
		v.swap(6, 0, empty, []event{{6, pumpkin(1)}}, event{6, empty})
		v.swap(5, 0, empty, nil, event{5, pumpkin(1)}, event{36, pumpkin(3)})
		v.swap(5, 0, empty, nil)
		v.put("hotbar.1 with iron_helmet")
		v.swap(5, 1, empty, []event{{5, helmet}, {37, pumpkin(1)}})
		v.swap(5, 0, empty, nil, event{5, pumpkin(1)}, event{36, pumpkin(2)}, event{38, helmet})
		v.swap(5, 40, empty, nil, event{5, empty}, event{45, pumpkin(1)})
		v.swap(45, 40, empty, nil)
		v.swap(45, 0, empty, nil, event{36, pumpkin(1)}, event{45, pumpkin(2)})
		v.swap(36, 0, empty, nil)
		v.swap(36, 9, empty, []event{{36, empty}}, event{36, pumpkin(1)})
		click(36, 0, pumpkin(1), []event{{36, empty}})
		v.swap(45, 1, empty, nil, event{37, pumpkin(2)}, event{45, pumpkin(1)}, event{-1, pumpkin(1)})
		v.sendPredictedClick(m.t, -1, 9, 40, 2, empty, false, nil)
		v.checkPlayerPickup(m, 9, pumpkin(1), map[int32]server.ItemStack{9: pumpkin(1), 37: pumpkin(2), 38: helmet})
		click(36, 0, empty, []event{{36, pumpkin(1)}})

		v.put("armor.head with carved_pumpkin[enchantments={binding_curse:1}]")
		v.swap(5, 2, empty, nil)
		v.swap(5, 3, empty, nil)
		noteUseCondition(m.t, m.movingBorderDriver, "if data entity @s equipment.head")
		movingBorderReply(m.t, m.command("gamemode creative"), "commands.gamemode.success.self")
		v.sendPredictedClick(m.t, -1, 5, 3, 2, empty, false, nil)
		m.query(m.client.EntityID, nil)
		noteUseCondition(m.t, m.movingBorderDriver, "if items entity @s hotbar.3 carved_pumpkin")
	})
}

func TestPlayerCraftSwapWireParity(t *testing.T) {
	runEntityReach(t, "SwapRecipe", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		log := func(n int32) server.ItemStack { return craftMoveStack("oak_log", n) }
		plank := craftMoveStack("oak_planks", 4)
		button := craftMoveStack("oak_button", 1)
		m.command("scoreboard objectives add making minecraft.crafted:minecraft.oak_planks")
		v.put("hotbar.0 with oak_log 2")
		v.swap(1, 0, empty, nil, event{0, plank}, event{1, log(2)}, event{36, empty})
		v.swap(0, 40, empty, nil, event{0, plank}, event{1, log(1)}, event{45, plank})
		v.swap(0, 40, empty, nil)
		v.swap(0, 0, empty, []event{{1, empty}, {36, plank}}, event{0, empty})
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s making matches 8")

		v.put("hotbar.0 with oak_log 2")
		v.put("hotbar.1 with oak_log 2")
		v.swap(1, 0, empty, []event{{1, log(2)}, {36, empty}}, event{0, plank})
		v.swap(1, 1, empty, nil, event{0, plank})
		v.swap(1, 40, empty, nil, event{0, button}, event{1, plank}, event{45, log(2)})
		v.sendPredictedClick(m.t, -1, 1, 1, 2, empty, false, nil)
		v.checkPlayerPickup(m, 1, empty, map[int32]server.ItemStack{0: plank, 1: log(2), 37: plank, 45: log(2)}, event{0, plank})
		v.swap(1, 0, empty, nil, event{0, empty}, event{1, empty}, event{36, log(2)})
		v.swap(0, 0, empty, nil)
		noteUseCondition(m.t, m.movingBorderDriver, "if score @s making matches 8")
	})
}

func TestPlayerSwapFullInventoryParity(t *testing.T) {
	runEntityReach(t, "SwapFull", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		t := m.t
		empty := server.ItemStack{}
		stone := craftMoveStack("stone", 64)
		pumpkin := craftMoveStack("carved_pumpkin", 1)
		m.command("scoreboard objectives add tossed minecraft.dropped:minecraft.iron_helmet")
		slots := map[int32]server.ItemStack{}
		for i := int32(9); i <= 44; i++ {
			name := fmt.Sprintf("inventory.%d", i-9)
			if i >= 36 {
				name = fmt.Sprintf("hotbar.%d", i-36)
			}
			v.put(name + " with stone 64")
			slots[i] = stone
		}
		v.put("hotbar.4 with carved_pumpkin 2")
		v.put("armor.head with iron_helmet")
		slots[5], slots[40] = pumpkin, pumpkin
		v.sendPredictedClick(t, -1, 5, 4, 2, empty, false, nil)
		var dropped int32
		snapshot := false
		itemType, _ := server.EntityTypeID("item")
		player := m.query(m.client.EntityID, func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlaySpawnEntity:
				spawn, ok := dfDecodeSpawn(p.Data)
				if !ok || dropped != 0 || snapshot || spawn.typ != itemType || spawn.x != .5 || spawn.z != .5 || spawn.y != -60+float64(float32(1.62))-float64(float32(.3)) {
					t.Fatalf("unexpected drop %+v", spawn)
				}
				dropped = spawn.eid
			case server.IDPlayContainerContent:
				r := protocol.NewPacketReader(p.Data)
				if id, err := r.VarInt(); err != nil || id != 0 || snapshot || dropped == 0 {
					t.Fatalf("unexpected snapshot %x", p.Data)
				}
				v.readDropMenuSnapshot(t, r, 46, empty, slots)
				snapshot = true
			case server.IDPlayContainerSlot, server.IDPlaySetCarriedItem, server.IDPlaySetPlayerInventory:
				t.Fatalf("unexpected packet %#x %x", p.ID, p.Data)
			}
		})
		if !snapshot {
			t.Fatal("missing inventory after overflow")
		}
		tag := m.query(dropped, nil)
		uuid, _ := player["UUID"].([]int32)
		thrower, _ := tag["Thrower"].([]int32)
		if !heldNoteHeadStackIs(allayPickupGroundStack(tag), "minecraft:iron_helmet", 1) || tag["PickupDelay"] != int16(40) || len(uuid) != 4 || !slices.Equal(thrower, uuid) || tag["Owner"] != nil {
			t.Fatalf("helmet tag %v", tag)
		}
		noteUseCondition(t, m.movingBorderDriver, "if score @s tossed matches 1")
		m.command("kill @e[type=item]")
		movingBorderReply(t, m.command("gamemode creative"), "commands.gamemode.success.self")
		v.put("hotbar.4 with carved_pumpkin 2")
		v.put("armor.head with iron_helmet")
		v.sendPredictedClick(t, -1, 5, 4, 2, empty, false, nil)
		v.checkPlayerPickup(m, 5, empty, slots)
		noteUseCondition(t, m.movingBorderDriver, "unless entity @e[type=item]")
		noteUseCondition(t, m.movingBorderDriver, "if score @s tossed matches 1")
	})
}

// The stock 26.2 client predicts an empty result on both takes.
// With one log remaining this needs a second preview as a correction.
func TestStockPlayerSwapWireParity(t *testing.T) {
	runEntityReach(t, "SwapStock", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		helmet := craftMoveStack("iron_helmet", 1)
		pumpkin := func(n int32) server.ItemStack { return craftMoveStack("carved_pumpkin", n) }
		plank := craftMoveStack("oak_planks", 4)
		log := func(n int32) server.ItemStack { return craftMoveStack("oak_log", n) }
		v.put("hotbar.0 with carved_pumpkin 4")
		v.put("hotbar.1 with iron_helmet")
		v.put("hotbar.2 with oak_log 2")
		v.swap(5, 0, empty, []event{{36, pumpkin(3)}, {5, pumpkin(1)}})
		v.swap(5, 1, empty, []event{{37, pumpkin(1)}, {5, helmet}})
		v.swap(5, 0, empty, []event{{39, helmet}, {36, pumpkin(2)}, {5, pumpkin(1)}})
		v.swap(5, 40, empty, []event{{5, empty}, {45, pumpkin(1)}})
		v.swap(5, 3, empty, []event{{39, empty}, {5, helmet}})
		click := playerPickupClicks(m, v.crafterMenuViewer)
		click(45, 0, pumpkin(1), []event{{45, empty}})
		click(36, 0, empty, []event{{36, pumpkin(3)}})
		v.swap(1, 2, empty, []event{{1, log(2)}, {38, empty}}, event{0, plank})
		v.swap(0, 40, empty, []event{{0, empty}, {1, log(1)}, {45, plank}}, event{0, plank}, event{0, plank})
		v.swap(0, 2, empty, []event{{0, empty}, {1, empty}, {38, plank}}, event{0, empty})
		v.stalePlayerPickup(m.t, 9, empty, map[int32]server.ItemStack{5: helmet, 36: pumpkin(3), 37: pumpkin(1), 38: plank, 45: plank})
	})
}
