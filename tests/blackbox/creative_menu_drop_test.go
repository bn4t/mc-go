//go:build blackbox

package blackbox

import (
	"context"
	"maps"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCreativeMenuDropParity(t *testing.T) {
	const player, watcher = "CreativeDrop", "CreativeWatch"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(player, watcher)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(player, 4)
			s.SetOpLevel(watcher, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, player)
			viewer := compactSaveOpen(t, ctx, endpoint.addr, 776, watcher)
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			actorPos := [3]float64{7.5, 162, 8.5}
			placeNoteUsePlayer(t, ctx, actor, actorPos)
			placeNoteUsePlayer(t, ctx, viewer, [3]float64{5.5, 162, 10.5})
			movingBorderReply(t, d.command("item replace entity @s hotbar.0 with minecraft:stick 2"), "commands.item.entity.set.success.single")
			movingBorderReply(t, d.command("item replace entity @s weapon.offhand with minecraft:coal 4"), "commands.item.entity.set.success.single")
			for _, objective := range []struct{ name, criterion string }{
				{"MenuDrops", "minecraft.custom:minecraft.drop"},
				{"MenuEmeralds", "minecraft.dropped:minecraft.emerald"},
			} {
				movingBorderReply(t, d.command("scoreboard objectives add "+objective.name+" "+objective.criterion),
					"commands.scoreboard.objectives.add.success")
				movingBorderReply(t, d.command("scoreboard players set @s "+objective.name+" 0"), "commands.scoreboard.players.set.success.single")
			}
			handSentinels := [2]noteUseStack{{Item: "minecraft:stick", Count: 2}, {Item: "minecraft:coal", Count: 4}}
			const arena = "@e[type=minecraft:item,x=7.5,y=163,z=8.5,distance=..4]"
			tx := int32(2100)
			for _, lane := range []struct {
				name     string
				creative bool
				slot     int16
				item     string
				count    int32
			}{
				{"survival_drop", false, -1, "emerald", 3},
				{"creative_slot", true, 38, "gold_ingot", 2},
				{"creative_drop", true, -1, "emerald", 3},
			} {
				if !t.Run(lane.name, func(t *testing.T) {
					d.t = t
					mode, modeID := "survival", int32(server.GameModeSurvival)
					if lane.creative {
						mode, modeID = "creative", int32(server.GameModeCreative)
					}
					if lane.name == "creative_slot" {
						movingBorderReply(t, d.command("gamemode creative @s"), "commands.gamemode.success.self")
					}
					noteUseCondition(t, &d, "if entity @s[gamemode="+mode+"]")
					noteUseCondition(t, &d, "unless entity "+arena)
					tx++
					if hands := queryNoteUseHands(t, ctx, actor, tx); hands != handSentinels {
						t.Fatalf("initial hands=%v, want %v", hands, handSentinels)
					}
					tx++
					initial := queryCakeParityTag(t, ctx, actor, tx, actor.EntityID)
					if initial["playerGameType"] != modeID || initial["SelectedItemSlot"] != int32(0) {
						t.Fatalf("initial mode or selected slot: mode=%#v slot=%#v", initial["playerGameType"], initial["SelectedItemSlot"])
					}
					actorUUID, ok := initial["UUID"].([]int32)
					if !ok || len(actorUUID) != 4 {
						t.Fatalf("actor UUID is not a four-entry TAG_Int_Array: %#v", initial["UUID"])
					}
					hotbar2 := noteUseStack{}
					if lane.name == "creative_drop" {
						hotbar2 = noteUseStack{Item: "minecraft:gold_ingot", Count: 2}
					}
					inventory := readCreativeDropInventory(t, initial)
					if got := inventory[2]; got != hotbar2 || creativeDropHasEmerald(inventory) {
						t.Fatalf("initial inventory control mismatch: hotbar.2=%+v inventory=%#v", got, initial["Inventory"])
					}
					score := func(name string) int32 {
						return readEndReturnInteger(t, &d, "scoreboard players get @s "+name, "commands.scoreboard.players.get.success")
					}
					drops, emeralds := score("MenuDrops"), score("MenuEmeralds")
					noteUseFence(t, ctx, actor, "creative-drop-owner-ready-"+lane.name, nil)
					noteUseFence(t, ctx, viewer, "creative-drop-watcher-ready-"+lane.name, nil)

					var packet protocol.Buffer
					packet.Short(lane.slot)
					packet.VarInt(lane.count)
					packet.VarInt(world.ItemIDs[lane.item])
					packet.VarInt(0)
					packet.VarInt(0)
					if err := actor.SendPacket(server.IDPlayCreativeSlotSB, packet.Bytes()); err != nil {
						t.Fatal(err)
					}

					owner, other := newAllayPickupWire(t), newAllayPickupWire(t)
					tx++
					// The entity query follows the Creative packet on the native
					// gameplay queue. Ordinary command replies can overtake it.
					after := queryAllayPickupEntity(t, ctx, actor, actor.EntityID, [4]int32(actorUUID), tx, owner.observe)
					from, to := waitNotePlaybackTicks(t, ctx, actor, 4, owner.observe)
					noteUseFence(t, ctx, actor, "creative-drop-owner-after-"+lane.name, owner.observe)
					noteUseFence(t, ctx, viewer, "creative-drop-watcher-after-"+lane.name, other.observe)
					tx++
					hands := queryNoteUseHands(t, ctx, actor, tx)
					if lane.slot == 38 {
						inventory[2] = noteUseStack{Item: "minecraft:gold_ingot", Count: 2}
					}
					items := readCreativeDropInventory(t, after)
					if hands != handSentinels || after["playerGameType"] != modeID || after["SelectedItemSlot"] != int32(0) ||
						!maps.Equal(items, inventory) {
						t.Fatalf("inventory differs: hands=%+v got=%v want=%v", hands, items, inventory)
					}
					afterDrops, afterEmeralds := score("MenuDrops"), score("MenuEmeralds")
					t.Logf("mode=%s slot=%d packet=%x world=%d->%d owner=%+v watcher=%+v hands=%v hotbar.2=%v drops=%d->%d emeralds=%d->%d",
						mode, lane.slot, packet.Bytes(), from, to, owner.spawns, other.spawns, hands, items[2],
						drops, afterDrops, emeralds, afterEmeralds)

					if lane.name != "creative_drop" {
						if len(owner.spawns) != 0 || len(other.spawns) != 0 || afterDrops != drops || afterEmeralds != emeralds {
							t.Fatalf("slot write or Survival control unexpectedly dropped an item")
						}
						noteUseCondition(t, &d, "unless entity "+arena)
						return
					}
					if afterDrops != drops+1 || afterEmeralds != emeralds+lane.count {
						t.Fatalf("Creative drop changed stats by (%d, %d), want (1, %d)",
							afterDrops-drops, afterEmeralds-emeralds, lane.count)
					}
					if len(owner.spawns) != 1 || len(other.spawns) != 1 {
						t.Fatalf("Creative drop did not pair one item to each client")
					}
					drop, observed := owner.spawns[0], other.spawns[0]
					if drop.id == actor.EntityID || drop.uuid == [4]int32(actorUUID) || drop.id != observed.id || drop.uuid != observed.uuid {
						t.Fatalf("owner and watcher saw different drops: owner=%+v watcher=%+v", drop, observed)
					}
					for _, spawn := range []allayPickupItemSpawn{drop, observed} {
						for i, value := range spawn.position {
							if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value-actorPos[i]) > 2 {
								t.Fatalf("dropped item started outside the actor's arena: %v", spawn.position)
							}
						}
					}
					tx++
					typed := queryAllayPickupEntity(t, ctx, actor, drop.id, drop.uuid, tx, owner.observe)
					item, _ := typed["Item"].(map[string]any)
					if !heldNoteHeadStackIs(item, "minecraft:emerald", 3) {
						t.Fatalf("Creative drop %d contained %#v, want emerald x3", drop.id, typed)
					}
					thrower, ok := typed["Thrower"].([]int32)
					if !ok || !slices.Equal(thrower, actorUUID) {
						t.Fatalf("item Thrower=%#v, want actor UUID %v as TAG_Int_Array", typed["Thrower"], actorUUID)
					}
					pickupDelay, ok := typed["PickupDelay"].(int16)
					if !ok || pickupDelay <= 0 || pickupDelay == 32767 {
						t.Fatalf("item PickupDelay=%#v, want finite positive pickup grace as TAG_Short", typed["PickupDelay"])
					}
					noteUseCondition(t, &d, "if entity "+arena)
					t.Logf("live item id=%d uuid=%v stack=%#v thrower=%v pickup_delay=%d",
						drop.id, drop.uuid, item, thrower, pickupDelay)
				}) {
					return
				}
			}
		})
	}
}

func readCreativeDropInventory(t *testing.T, root map[string]any) map[int8]noteUseStack {
	t.Helper()
	inventory, ok := root["Inventory"].(nbt.List)
	if !ok || inventory.Elem != nbt.TagCompound {
		t.Fatalf("player inventory is not a TAG_List of compounds: %#v", root["Inventory"])
	}
	slots := make(map[int8]noteUseStack, len(inventory.Items))
	for _, raw := range inventory.Items {
		item, ok := raw.(map[string]any)
		slot, hasSlot := item["Slot"].(int8)
		name, hasName := item["id"].(string)
		count, hasCount := item["count"].(int32)
		if !hasCount && item["count"] == nil {
			count, hasCount = 1, true
		}
		if !ok || !hasSlot || !hasName || !hasCount || count <= 0 || slots[slot].Item != "" {
			t.Fatalf("invalid typed player stack: %#v", raw)
		}
		slots[slot] = noteUseStack{Item: name, Count: count}
	}
	return slots
}

func creativeDropHasEmerald(slots map[int8]noteUseStack) bool {
	for _, stack := range slots {
		if stack.Item == "minecraft:emerald" {
			return true
		}
	}
	return false
}
