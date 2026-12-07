//go:build blackbox

package blackbox

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCrafterCursorDropParity(t *testing.T) {
	testOutsideCursorDropParity(t, "crafter", 7, 46, false)
}

func TestPlayerInventoryCursorDropParity(t *testing.T) {
	testOutsideCursorDropParity(t, "", 0, 46, false)
}

func TestBarrelCursorDropParity(t *testing.T) {
	testOutsideCursorDropParity(t, "barrel", 2, 63, false)
}

func TestChestCursorDropParity(t *testing.T) {
	testOutsideCursorDropParity(t, "chest", 2, 63, false)
}

func TestFurnaceCursorDropParity(t *testing.T) {
	testOutsideCursorDropParity(t, "furnace", 14, 39, false)
}

func TestHopperCursorDropParity(t *testing.T) {
	testOutsideCursorDropParity(t, "hopper", 16, 41, false)
}

func TestCraftingTableCursorDropParity(t *testing.T) {
	testOutsideCursorDropParity(t, "crafting_table", 12, 46, false)
}

func TestCrafterStaleNamedCursorDropParity(t *testing.T) {
	testOutsideCursorDropParity(t, "crafter", 7, 46, true)
}

func TestPlayerInventoryStaleNamedCursorDropParity(t *testing.T) {
	testOutsideCursorDropParity(t, "", 0, 46, true)
}

func testOutsideCursorDropParity(t *testing.T, block string, kind, size int32, staleNamed bool) {
	t.Helper()
	const actor = "OutsideDrop"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			defer peer.Close()
			command := func(cmd, key string) []any {
				t.Helper()
				return movingBorderReply(t, capturePlayCommand(t, peer, cmd), key)
			}
			command("tp @s 8.5 -60 10.5", "commands.teleport.success.location.single")
			if err := peer.Move(8.5, -60, 10.5, 180, 15, true); err != nil {
				t.Fatal(err)
			}
			switch block {
			case "crafter":
				command(`setblock 8 -60 8 minecraft:crafter{Items:[{Slot:0b,id:"minecraft:oak_planks",count:2},{Slot:3b,id:"minecraft:oak_planks",count:2}]}`, "commands.setblock.success")
			case "":
			default:
				command("setblock 8 -60 8 minecraft:"+block, "commands.setblock.success")
			}
			quartzItem := "minecraft:quartz"
			quartzName := ""
			if staleNamed {
				quartzName = "Drop sample"
				quartzItem += `[custom_name="Drop sample"]`
			}
			command("item replace entity @s hotbar.0 with "+quartzItem+" 4", "commands.item.entity.set.success.single")
			command("item replace entity @s hotbar.1 with minecraft:emerald 2", "commands.item.entity.set.success.single")
			command("scoreboard objectives add CursorDrops minecraft.custom:minecraft.drop", "commands.scoreboard.objectives.add.success")
			command("scoreboard objectives add QuartzDropped minecraft.dropped:minecraft.quartz", "commands.scoreboard.objectives.add.success")
			for _, objective := range []string{"CursorDrops", "QuartzDropped"} {
				command("scoreboard players set @s "+objective+" 0", "commands.scoreboard.players.set.success.single")
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			driver := movingBorderDriver{t: t, ctx: ctx, client: peer}
			ownerTag := queryCakeParityTag(t, ctx, peer, 710, peer.EntityID)
			owner, ok := ownerTag["UUID"].([]int32)
			if !ok || len(owner) != 4 {
				t.Fatalf("player UUID is not a four-entry TAG_Int_Array: %v", ownerTag["UUID"])
			}
			command("tick freeze", "commands.tick.status.frozen")
			empty := server.ItemStack{}
			quartz := server.ItemStack{ID: world.ItemIDs["quartz"], Count: 4, Name: quartzName}
			remainder := quartz
			remainder.Count = 3
			emerald := server.ItemStack{ID: world.ItemIDs["emerald"], Count: 2}
			v := &crafterMenuViewer{peer: peer}
			staleSlots := map[int32]server.ItemStack{37: emerald}
			hotbar := int16(size - 9)
			switch block {
			case "crafter":
				v = openCrafterMenuViewer(t, peer, map[int32]namedLootStack{
					0: {"oak_planks", 2}, 3: {"oak_planks", 2}, 36: {"quartz", 4}, 37: {"emerald", 2}, 45: {"stick", 4},
				})
				var cursorUpdate []crafterCursorEvent
				if staleNamed {
					cursorUpdate = []crafterCursorEvent{{-1, quartz}}
					planks := server.ItemStack{ID: world.ItemIDs["oak_planks"], Count: 2}
					staleSlots[0], staleSlots[3] = planks, planks
					staleSlots[45] = server.ItemStack{ID: world.ItemIDs["stick"], Count: 4}
				}
				v.sendCursorPrediction(t, 36, 0, 0, quartz, false, cursorUpdate, crafterCursorEvent{36, empty})
			case "":
				v.stalePlayerPickup(t, 36, quartz, map[int32]server.ItemStack{37: emerald})
			default:
				v = openBlockMenuViewer(t, peer, kind, size, map[int32]namedLootStack{
					int32(hotbar): {"quartz", 4}, int32(hotbar + 1): {"emerald", 2},
				})
				v.sendCursorPrediction(t, hotbar, 0, 0, empty, false, []crafterCursorEvent{{hotbar, empty}, {-1, quartz}})
			}
			checkNoDrop := func(slot int16, button byte) {
				t.Helper()
				v.sendPredictedClick(t, v.state, slot, button, 0, quartz, false, nil)
				wire := newAllayPickupWire(t)
				for _, p := range capturePlayCommand(t, peer, "version", server.IDPlaySpawnEntity, server.IDPlaySetCursorItem) {
					if p.ID == server.IDPlaySetCursorItem {
						t.Fatalf("unexpected cursor packet after slot %d button %d: %x", slot, button, p.Data)
					}
					wire.observe(p)
				}
				if len(wire.spawns) != 0 {
					t.Fatalf("unexpected drop after slot %d button %d: %v", slot, button, wire.spawns)
				}
			}
			if !staleNamed {
				checkNoDrop(-998, 1)
				checkNoDrop(-999, 2)
			}

			drop := func(button byte, predicted server.ItemStack, cursorUpdate []server.ItemStack, item string, count int32, tx int32) {
				t.Helper()
				state := v.state
				stale := staleNamed && item == "quartz"
				wantName := ""
				if stale {
					state = (state - 1) & 32767
					wantName = quartzName
				}
				v.sendPredictedClick(t, state, -999, button, 0, predicted, false, nil)
				wire := newAllayPickupWire(t)
				var cursorPackets []server.ItemStack
				full := false
				properties := int16(0)
				observe := func(p conformance.Packet) {
					t.Helper()
					wire.observe(p)
					switch p.ID {
					case server.IDPlaySetCursorItem:
						r := protocol.NewPacketReader(p.Data)
						stack, err := readSlotBB(r)
						if err != nil || r.Remaining() != 0 {
							t.Fatalf("invalid drop cursor packet: %x (%v)", p.Data, err)
						}
						cursorPackets = append(cursorPackets, stack)
					case server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlayContainerProperty:
						r := protocol.NewPacketReader(p.Data)
						id, err := r.VarInt()
						if err != nil || id != v.window {
							return
						}
						switch p.ID {
						case server.IDPlayContainerContent:
							if !stale || full {
								t.Fatalf("unexpected outside-drop snapshot: %x", p.Data)
							}
							v.readDropMenuSnapshot(t, r, size, cursorUpdate[0], staleSlots)
							full = true
						case server.IDPlayContainerProperty:
							index, a := r.Short()
							value, b := r.Short()
							if !full || block != "crafter" || a != nil || b != nil || index != properties || value != 0 || r.Remaining() != 0 {
								t.Fatalf("unexpected outside-drop property: %x", p.Data)
							}
							properties++
						default:
							t.Fatalf("outside drop sent a menu update: %x", p.Data)
						}
					}
				}
				wait, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				waitNoteUsePacket(t, wait, peer, "outside-click item spawn", func(p conformance.Packet) bool {
					observe(p)
					return len(wire.spawns) > 0
				})
				spawn := wire.spawns[0]
				if spawn.position[0] != 8.5 || math.Abs(spawn.position[1]+58.68) > .00001 || spawn.position[2] != 10.5 {
					t.Fatalf("drop origin %v, want eye-height drop above the player", spawn.position)
				}
				if vx, vy, vz := spawn.motion[0], spawn.motion[1], spawn.motion[2]; math.Abs(vx) > .023 || vy < -.08 || vy > .13 || vz < -.314 || vz > -.266 {
					t.Fatalf("drop motion %v, want a forward throw with jitter", spawn.motion)
				}
				tag := queryAllayPickupEntity(t, ctx, peer, spawn.id, spawn.uuid, tx, observe)
				thrower, _ := tag["Thrower"].([]int32)
				stack := allayPickupGroundStack(tag)
				components, _ := stack["components"].(map[string]any)
				if !heldNoteHeadStackIs(stack, "minecraft:"+item, count) ||
					playerRotationTextBB(components["minecraft:custom_name"]) != wantName ||
					tag["PickupDelay"] != int16(40) || !slices.Equal(thrower, owner) {
					t.Fatalf("typed drop %s x%d with 40-tick grace and player thrower: %v", item, count, tag)
				}
				for _, p := range capturePlayCommand(t, peer, "version", server.IDPlaySpawnEntity, server.IDPlaySetCursorItem,
					server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlayContainerProperty) {
					observe(p)
				}
				if stale {
					wantProperties := int16(0)
					if block == "crafter" {
						wantProperties = 10
					}
					if !full || properties != wantProperties {
						t.Fatalf("stale outside drop gave snapshot=%t with %d properties, want one snapshot and %d properties", full, properties, wantProperties)
					}
					cursorUpdate = nil
				}
				if len(wire.spawns) != 1 || !slices.Equal(cursorPackets, cursorUpdate) {
					t.Fatalf("drop spawned %d items with cursor packets %v, want one spawn and cursor %v", len(wire.spawns), cursorPackets, cursorUpdate)
				}
			}
			drop(1, quartz, []server.ItemStack{remainder}, "quartz", 1, 711)
			drop(0, remainder, []server.ItemStack{empty}, "quartz", 3, 712)
			v.sendCursorPrediction(t, -999, 0, 0, quartz, false, []crafterCursorEvent{{-1, empty}})
			switch block {
			case "crafter":
				v.sendCursorPrediction(t, 37, 0, 0, emerald, false, nil, crafterCursorEvent{37, empty})
			case "":
				v.stalePlayerPickup(t, 37, emerald, nil)
			default:
				v.sendCursorPrediction(t, hotbar+1, 0, 0, empty, false, []crafterCursorEvent{{hotbar + 1, empty}, {-1, emerald}})
			}
			drop(0, empty, nil, "emerald", 2, 713)
			for _, score := range []struct {
				objective string
				want      int32
			}{{"CursorDrops", 3}, {"QuartzDropped", 4}} {
				got := readEndReturnInteger(t, &driver, "scoreboard players get @s "+score.objective, "commands.scoreboard.players.get.success")
				if got != score.want {
					t.Fatalf("%s statistic is %d, want %d", score.objective, got, score.want)
				}
			}
		})
	}
}

func (v *crafterMenuViewer) stalePlayerPickup(t *testing.T, slot int16, carried server.ItemStack, slots map[int32]server.ItemStack) {
	t.Helper()
	// The full snapshot after a stale pickup establishes the authoritative state
	// to echo in subsequent outside clicks.
	v.sendPredictedClick(t, -1, slot, 0, 0, server.ItemStack{}, false, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	waitNoteUsePacket(t, ctx, v.peer, "player pickup snapshot", func(p conformance.Packet) bool {
		if p.ID != server.IDPlayContainerContent {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		if id, err := r.VarInt(); err != nil || id != 0 {
			t.Fatalf("invalid player inventory snapshot ID: %x", p.Data)
		}
		v.readDropMenuSnapshot(t, r, 46, carried, slots)
		return true
	})
}

func (v *crafterMenuViewer) readDropMenuSnapshot(t *testing.T, r *protocol.PacketReader, wantSize int32, carried server.ItemStack, slots map[int32]server.ItemStack) {
	t.Helper()
	state, a := r.VarInt()
	size, b := r.VarInt()
	if a != nil || b != nil || state < 0 || state > 32767 || size != wantSize {
		t.Fatalf("invalid menu snapshot: state %d, size %d, errors %v/%v", state, size, a, b)
	}
	for i := int32(0); i < size; i++ {
		got, err := readSlotBB(r)
		if err != nil || got != slots[i] {
			t.Fatalf("menu slot %d is %v, want %v: %v", i, got, slots[i], err)
		}
	}
	got, err := readSlotBB(r)
	if err != nil || got != carried || r.Remaining() != 0 {
		t.Fatalf("menu cursor is %v, want %v: %v", got, carried, err)
	}
	if v.state != 0 && state != (v.state+1)&32767 {
		t.Fatalf("menu state after recovery is %d, want %d", state, (v.state+1)&32767)
	}
	v.state = state
}
