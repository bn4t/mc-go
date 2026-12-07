//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCrafterPreviewWireParity(t *testing.T) {
	const actor = "CrafterPreview"
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)}, func(s *server.Server) {
			s.WorldDir = goWorld
			s.SetOpLevel(actor, 4)
		})
	defer targets.cleanup()

	for _, target := range []struct{ name, addr, dir string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")}, {"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			defer peer.Close()
			tag := `{text:"Recipe preview",color:"gold",bold:1b}`
			title := map[string]any{"text": "Recipe preview", "color": "gold", "bold": int8(1)}
			movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 8.5 -60 10.5"), "commands.teleport.success.location.single")
			if err := peer.Move(8.5, -60, 10.5, 180, 15, true); err != nil {
				t.Fatal(err)
			}
			movingBorderReply(t, capturePlayCommand(t, peer, "item replace entity @s inventory.0 with minecraft:emerald 2"), "commands.item.entity.set.success.single")
			movingBorderReply(t, capturePlayCommand(t, peer, "item replace entity @s hotbar.8 with minecraft:quartz 3"), "commands.item.entity.set.success.single")
			setup := fmt.Sprintf(`setblock 8 -60 8 minecraft:crafter{CustomName:%s,Items:[{Slot:0b,id:"minecraft:oak_planks",count:2},{Slot:3b,id:"minecraft:oak_planks",count:3}]}`, tag)
			movingBorderReply(t, capturePlayCommand(t, peer, setup), "commands.setblock.success")

			want := map[int16]namedLootStack{
				0: {"oak_planks", 2}, 3: {"oak_planks", 3}, 9: {"emerald", 2}, 44: {"quartz", 3}, 45: {"stick", 4},
			}
			open := func(sequence int32) (window, state int32, valid bool) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				var received bool
				observe := func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlayOpenScreen:
						id, a := r.VarInt()
						menu, b := r.VarInt()
						gotTitle, c := nbt.ReadUnnamed(pktReader{r})
						if a != nil || b != nil || c != nil || id <= 0 || menu != 7 || r.Remaining() != 0 {
							t.Fatalf("invalid crafter Open Screen: %x", p.Data)
						}
						window = id
						if !reflect.DeepEqual(gotTitle, title) {
							t.Errorf("crafter title = %#v, want %#v", gotTitle, title)
						}
					case server.IDPlayContainerContent:
						id, err := r.VarInt()
						if err != nil || id == 0 || id != window {
							return
						}
						received = true
						s, a := r.VarInt()
						count, b := r.VarInt()
						if a != nil || b != nil || s != 1 || count != 46 {
							t.Errorf("crafter opening state = %d and size = %d, want state 1 and size 46", s, count)
							return
						}
						state = s
						got := make(map[int16]namedLootStack)
						for i := int32(0); i < count; i++ {
							if stack := readCrafterWireStack(t, r); stack.count != 0 {
								got[int16(i)] = stack
							}
						}
						cursor := readCrafterWireStack(t, r)
						if cursor.count != 0 || r.Remaining() != 0 || !maps.Equal(got, want) {
							t.Errorf("crafter opening slots = %v and cursor = %v, want %v and empty cursor", got, cursor, want)
							return
						}
						valid = true
					}
				}
				sendHeldNoteHeadUse(t, ctx, peer, [3]int32{8, -60, 8}, 3, [3]float32{.5, .5, 1}, sequence, observe)
				if !received {
					if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						observe(p)
						return received
					}); err != nil {
						t.Fatal(err)
					}
				}
				return
			}
			window, state, valid := open(1)
			if !valid {
				return
			}

			replace := func(item string, count int32, result namedLootStack) {
				t.Helper()
				type slotUpdate struct {
					index int16
					stack namedLootStack
				}
				var updates []slotUpdate
				observe := func(p conformance.Packet) {
					if p.ID != server.IDPlayContainerSlot {
						return
					}
					r := protocol.NewPacketReader(p.Data)
					id, a := r.VarInt()
					if a != nil || id != window {
						return
					}
					newState, b := r.VarInt()
					slot, c := r.Short()
					stack := readCrafterWireStack(t, r)
					if b != nil || c != nil || r.Remaining() != 0 || newState != state+1 {
						t.Fatalf("invalid crafter slot update after state %d: %x", state, p.Data)
					}
					state = newState
					updates = append(updates, slotUpdate{slot, stack})
				}
				command := fmt.Sprintf("item replace block 8 -60 8 container.3 with minecraft:%s %d", item, count)
				replies := capturePlayCommand(t, peer, command, server.IDPlayContainerSlot)
				movingBorderReply(t, replies, "commands.item.block.set.success")
				for _, p := range replies {
					observe(p)
				}
				if len(updates) < 2 {
					ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
					defer cancel()
					if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						observe(p)
						return len(updates) >= 2
					}); err != nil {
						t.Fatalf("crafter updates for %q: %v, error %v", item, updates, err)
					}
				}
				wantUpdates := []slotUpdate{{3, namedLootStack{item, count}}, {45, result}}
				if !reflect.DeepEqual(updates, wantUpdates) {
					t.Fatalf("crafter updates = %v, want %v", updates, wantUpdates)
				}
			}
			replace("diamond", 1, namedLootStack{})
			replace("oak_planks", 3, namedLootStack{"stick", 4})

			for _, mode := range []int32{0, 1} {
				sendStaleCollectClick(t, peer, window, state, 45, mode)
				for _, p := range capturePlayCommand(t, peer, "version", server.IDPlayContainerSlot, server.IDPlaySetCursorItem, server.IDPlayContainerContent) {
					switch p.ID {
					case server.IDPlaySetCursorItem:
						if cursor := readCrafterWireStack(t, protocol.NewPacketReader(p.Data)); cursor.count != 0 {
							t.Errorf("mode %d took crafter preview onto cursor: %v", mode, cursor)
						}
					case server.IDPlayContainerSlot, server.IDPlayContainerContent:
						r := protocol.NewPacketReader(p.Data)
						if id, err := r.VarInt(); err == nil && id == window {
							t.Errorf("mode %d changed crafter window through packet %#x: %x", mode, p.ID, p.Data)
						}
					}
				}
			}
			var close protocol.Buffer
			close.VarInt(window)
			sendChatWirePacket(t, peer, server.IDPlayCloseContainerSB, close.Bytes())
			window, state, valid = open(2)
			if valid {
				checkCrafterHotbarSwap(t, &crafterMenuViewer{peer: peer, window: window, state: state}, target.dir)
			}
		})
	}
}

func checkCrafterHotbarSwap(t *testing.T, v *crafterMenuViewer, dir string) {
	t.Helper()
	setEnabled := func(enabled bool) {
		t.Helper()
		var change protocol.Buffer
		change.VarInt(2)
		change.VarInt(v.window)
		change.Bool(enabled)
		sendChatWirePacket(t, v.peer, server.IDPlayContainerSlotStateChangedSB, change.Bytes())
		v.expectSlotState(t, 2, enabled)
	}
	swap := func(want []crafterSlotDelta) {
		t.Helper()
		var click protocol.Buffer
		click.VarInt(v.window)
		click.VarInt(v.state)
		click.Short(2)
		click.Byte(8)
		click.VarInt(2)
		click.VarInt(0)
		click.Bool(false)
		sendChatWirePacket(t, v.peer, server.IDPlayClickContainerSB, click.Bytes())
		v.expectDeltas(t, want)
	}
	checkStorage := func(disabled, inserted bool) {
		t.Helper()
		movingBorderReply(t, capturePlayCommand(t, v.peer, "save-all flush"), "commands.save.success")
		block := zeroLootBlockEntities(t, dir)[[3]int{8, -60, 8}]
		slots, ok := block["disabled_slots"].([]int32)
		if block["id"] != "minecraft:crafter" || (disabled && (!ok || !slices.Equal(slots, []int32{2}))) || (!disabled && len(slots) != 0) {
			t.Fatalf("crafter save with disabled=%t: %#v", disabled, block)
		}
		grid := map[int8]namedLootStack{0: {"oak_planks", 2}, 3: {"oak_planks", 3}}
		inventory := map[int8]namedLootStack{9: {"emerald", 2}}
		if inserted {
			grid[2] = namedLootStack{"quartz", 3}
		} else {
			inventory[8] = namedLootStack{"quartz", 3}
		}
		checkSavedLootSlots(t, block["Items"], grid)
		checkNamedLootInventory(t, dir, v.peer.Username(), inventory)
	}
	setEnabled(false)
	checkStorage(true, false)
	swap(nil)
	checkStorage(true, false)
	setEnabled(true)
	swap([]crafterSlotDelta{{2, namedLootStack{"quartz", 3}}, {44, namedLootStack{}}, {45, namedLootStack{}}})
	checkStorage(false, true)
	swap([]crafterSlotDelta{{2, namedLootStack{}}, {44, namedLootStack{"quartz", 3}}, {45, namedLootStack{"stick", 4}}})
	checkStorage(false, false)
}

func readCrafterWireStack(t *testing.T, r *protocol.PacketReader) namedLootStack {
	t.Helper()
	stack, err := readSlotBB(r)
	if err != nil {
		t.Fatal(err)
	}
	if stack.Empty() {
		return namedLootStack{}
	}
	name, ok := world.ItemName(stack.ID)
	if !ok {
		t.Fatalf("unknown item %d", stack.ID)
	}
	return namedLootStack{strings.TrimPrefix(name, "minecraft:"), stack.Count}
}
