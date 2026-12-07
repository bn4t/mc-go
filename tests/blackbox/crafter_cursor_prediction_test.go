//go:build blackbox

package blackbox

import (
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCrafterCursorPredictionWireParity(t *testing.T) {
	const actor = "CrafterCursor"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			defer peer.Close()
			command := func(cmd, key string) {
				t.Helper()
				movingBorderReply(t, capturePlayCommand(t, peer, cmd), key)
			}
			command("tp @s 8.5 -60 10.5", "commands.teleport.success.location.single")
			if err := peer.Move(8.5, -60, 10.5, 180, 15, true); err != nil {
				t.Fatal(err)
			}
			command(`setblock 8 -60 8 minecraft:crafter{Items:[{Slot:0b,id:"minecraft:oak_planks",count:2},{Slot:3b,id:"minecraft:oak_planks",count:2}]}`, "commands.setblock.success")
			command("item replace entity @s hotbar.0 with minecraft:quartz 3", "commands.item.entity.set.success.single")
			command(`item replace entity @s hotbar.1 with minecraft:quartz[custom_name="Marked quartz"] 4`, "commands.item.entity.set.success.single")
			v := openCrafterMenuViewer(t, peer, map[int32]namedLootStack{
				0: {"oak_planks", 2}, 3: {"oak_planks", 2}, 36: {"quartz", 3}, 37: {"quartz", 4}, 45: {"stick", 4},
			})
			var disable protocol.Buffer
			disable.VarInt(1)
			disable.VarInt(v.window)
			disable.Bool(false)
			sendChatWirePacket(t, peer, server.IDPlayContainerSlotStateChangedSB, disable.Bytes())
			v.expectSlotState(t, 1, false)

			empty := server.ItemStack{}
			quartz := server.ItemStack{ID: world.ItemIDs["quartz"], Count: 3}
			marked := server.ItemStack{ID: quartz.ID, Count: 4, Name: "Marked quartz"}
			sticks := server.ItemStack{ID: world.ItemIDs["stick"], Count: 4}
			const cursor = -1
			for _, step := range []struct {
				name       string
				slot       int16
				prediction server.ItemStack
				hasPatch   bool
				want       []crafterCursorEvent
			}{
				{"correct empty cursor on preview", 45, empty, false, nil},
				{"incorrect pickup from preview", 45, sticks, false, []crafterCursorEvent{{cursor, empty}}},
				{"correct pickup prediction", 36, quartz, false, []crafterCursorEvent{{36, empty}}},
				{"correct carried cursor on preview", 45, quartz, false, nil},
				{"incorrect placement on preview", 45, empty, false, []crafterCursorEvent{{cursor, quartz}}},
				{"correct blocked prediction", 1, quartz, false, nil},
				{"wrong item count", 1, server.ItemStack{ID: quartz.ID, Count: 2}, false, []crafterCursorEvent{{cursor, quartz}}},
				{"unexpected component hash", 1, quartz, true, []crafterCursorEvent{{cursor, quartz}}},
				{"unexpected empty cursor", 1, empty, false, []crafterCursorEvent{{cursor, quartz}}},
				{"unexpected nonempty cursor", 2, quartz, false, []crafterCursorEvent{{2, quartz}, {45, empty}, {cursor, empty}}},
				{"correct grid pickup prediction", 2, quartz, false, []crafterCursorEvent{{2, empty}, {45, sticks}}},
				{"correct empty cursor", 36, empty, false, []crafterCursorEvent{{36, quartz}}},
				{"missing component hash", 37, server.ItemStack{ID: quartz.ID, Count: 4}, false, []crafterCursorEvent{{37, empty}, {cursor, marked}}},
				{"return component-bearing stack", 37, empty, false, []crafterCursorEvent{{37, marked}}},
			} {
				t.Log(step.name)
				v.sendCursorPrediction(t, step.slot, 0, 0, step.prediction, step.hasPatch, step.want)
			}

			oneQuartz := server.ItemStack{ID: quartz.ID, Count: 1}
			distributed := []crafterCursorEvent{{2, oneQuartz}, {6, oneQuartz}, {45, empty}}
			collected := []crafterCursorEvent{{2, empty}, {6, empty}, {45, sticks}}
			for _, step := range []struct {
				name       string
				slot       int16
				button     byte
				mode       int32
				prediction server.ItemStack
				want       []crafterCursorEvent
			}{
				{"pick up quartz for drag", 36, 0, 0, quartz, []crafterCursorEvent{{36, empty}}},
				{"wrong drag start prediction", -999, 0, 5, empty, []crafterCursorEvent{{cursor, quartz}}},
				{"correct drag over disabled slot", 1, 1, 5, quartz, nil},
				{"wrong drag input prediction", 2, 1, 5, oneQuartz, []crafterCursorEvent{{cursor, quartz}}},
				{"correct drag input prediction", 6, 1, 5, quartz, nil},
				{"correct drag end prediction", -999, 2, 5, oneQuartz, distributed},
				{"correct collect prediction", 36, 0, 6, quartz, collected},
				{"correct drag start prediction", -999, 0, 5, quartz, nil},
				{"correct first drag input prediction", 2, 1, 5, quartz, nil},
				{"correct second drag input prediction", 6, 1, 5, quartz, nil},
				{"wrong drag end prediction", -999, 2, 5, quartz, append(slices.Clone(distributed), crafterCursorEvent{cursor, oneQuartz})},
				{"wrong collect prediction", 36, 0, 6, oneQuartz, append(slices.Clone(collected), crafterCursorEvent{cursor, quartz})},
				{"wrong collect with no changes", 36, 0, 6, empty, []crafterCursorEvent{{cursor, quartz}}},
				{"return quartz after gestures", 36, 0, 0, empty, []crafterCursorEvent{{36, quartz}}},
			} {
				t.Log(step.name)
				v.sendCursorPrediction(t, step.slot, step.button, step.mode, step.prediction, false, step.want)
			}
			planks := server.ItemStack{ID: world.ItemIDs["oak_planks"], Count: 2}
			twoQuartz := server.ItemStack{ID: quartz.ID, Count: 2}
			for _, step := range []struct {
				name        string
				slot        int16
				carried     server.ItemStack
				predictions []crafterCursorEvent
				want        []crafterCursorEvent
			}{
				{"fully predicted hotbar pickup", 36, quartz, []crafterCursorEvent{{36, empty}}, nil},
				{"false changes on untouched and disabled slots", 1, quartz, []crafterCursorEvent{{1, quartz}, {0, empty}}, []crafterCursorEvent{{0, planks}, {1, empty}}},
				{"wrong input and cursor with correct preview", 2, quartz, []crafterCursorEvent{{45, empty}, {2, twoQuartz}}, []crafterCursorEvent{{2, quartz}, {cursor, empty}}},
				{"fully predicted grid pickup", 2, quartz, []crafterCursorEvent{{45, sticks}, {2, empty}}, nil},
				{"false change to read-only preview", 45, quartz, []crafterCursorEvent{{45, empty}}, []crafterCursorEvent{{45, sticks}}},
				{"fully predicted hotbar placement", 36, empty, []crafterCursorEvent{{36, quartz}}, nil},
				{"empty click without changes", 6, empty, nil, nil},
				{"out-of-range predictions", 6, empty, []crafterCursorEvent{{-1, quartz}, {46, quartz}}, nil},
				{"correct pickup slot with missing cursor hash", 37, server.ItemStack{ID: quartz.ID, Count: 4}, []crafterCursorEvent{{37, empty}}, []crafterCursorEvent{{cursor, marked}}},
				{"component-bearing slot with missing hash", 37, empty, []crafterCursorEvent{{37, server.ItemStack{ID: quartz.ID, Count: 4}}}, []crafterCursorEvent{{37, marked}}},
			} {
				t.Log(step.name)
				v.sendCursorPrediction(t, step.slot, 0, 0, step.carried, false, step.want, step.predictions...)
			}
			for _, step := range []struct {
				name        string
				slot        int16
				button      byte
				mode        int32
				carried     server.ItemStack
				predictions []crafterCursorEvent
				want        []crafterCursorEvent
			}{
				{"pickup before slot-predicted drag", 36, 0, 0, quartz, []crafterCursorEvent{{36, empty}}, nil},
				{"wrong drag-start slot and cursor", -999, 0, 5, empty, []crafterCursorEvent{{2, oneQuartz}}, []crafterCursorEvent{{2, empty}, {cursor, quartz}}},
				{"wrong drag selection on disabled slot", 1, 1, 5, quartz, []crafterCursorEvent{{1, oneQuartz}}, []crafterCursorEvent{{1, empty}}},
				{"correct slot prediction during drag selection", 2, 1, 5, quartz, []crafterCursorEvent{{2, empty}}, nil},
				{"select second input", 6, 1, 5, quartz, nil, nil},
				{"fully predicted drag completion", -999, 2, 5, oneQuartz, distributed, nil},
				{"partial collect prediction with untouched slot", 36, 0, 6, oneQuartz, []crafterCursorEvent{{45, sticks}, {6, oneQuartz}, {2, empty}, {0, empty}}, []crafterCursorEvent{{0, planks}, {6, empty}, {cursor, quartz}}},
				{"start second slot-predicted drag", -999, 0, 5, quartz, nil, nil},
				{"select first input again", 2, 1, 5, quartz, nil, nil},
				{"select second input again", 6, 1, 5, quartz, nil, nil},
				{"partially predicted drag completion", -999, 2, 5, oneQuartz, []crafterCursorEvent{{45, sticks}, {6, oneQuartz}}, []crafterCursorEvent{{2, oneQuartz}, {45, empty}}},
				{"fully predicted collect", 36, 0, 6, quartz, collected, nil},
				{"false player-slot prediction on no-op collect", 36, 0, 6, quartz, []crafterCursorEvent{{37, empty}}, []crafterCursorEvent{{37, marked}}},
				{"stow quartz after slot-predicted gestures", 36, 0, 0, empty, []crafterCursorEvent{{36, quartz}}, nil},
			} {
				t.Log(step.name)
				v.sendCursorPrediction(t, step.slot, step.button, step.mode, step.carried, false, step.want, step.predictions...)
			}
		})
	}
}

func TestCrafterStalePickupWireParity(t *testing.T) {
	const actor = "CrafterStale"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			defer peer.Close()
			command := func(cmd, key string) {
				t.Helper()
				movingBorderReply(t, capturePlayCommand(t, peer, cmd), key)
			}
			command("tp @s 8.5 -60 10.5", "commands.teleport.success.location.single")
			if err := peer.Move(8.5, -60, 10.5, 180, 15, true); err != nil {
				t.Fatal(err)
			}
			command(`setblock 8 -60 8 minecraft:crafter{Items:[{Slot:0b,id:"minecraft:oak_planks",count:2},{Slot:3b,id:"minecraft:oak_planks",count:2}]}`, "commands.setblock.success")
			command("item replace entity @s hotbar.0 with minecraft:emerald 2", "commands.item.entity.set.success.single")
			planks, sticks := namedLootStack{"oak_planks", 2}, namedLootStack{"stick", 4}
			slots := map[int32]namedLootStack{0: planks, 3: planks, 36: {"emerald", 2}, 45: sticks}
			v := openCrafterMenuViewer(t, peer, slots)
			var disable protocol.Buffer
			disable.VarInt(1)
			disable.VarInt(v.window)
			disable.Bool(false)
			sendChatWirePacket(t, peer, server.IDPlayContainerSlotStateChangedSB, disable.Bytes())
			v.expectSlotState(t, 1, false)

			previous := v.state
			if err := peer.Command("item replace block 8 -60 8 container.2 with minecraft:quartz 3"); err != nil {
				t.Fatal(err)
			}
			v.expectDeltas(t, []crafterSlotDelta{{2, namedLootStack{"quartz", 3}}, {45, namedLootStack{}}})

			for _, step := range []struct {
				name string
				slot int16
			}{{"live input pickup", 2}, {"blocked preview placement", 45}, {"blocked disabled placement", 1}} {
				t.Logf("%s using stale state %d after state %d", step.name, previous, v.state)
				sendStaleCollectClick(t, peer, v.window, previous, step.slot, 0)
				previous = v.state
				v.expectStaleCrafterSnapshot(t, slots, namedLootStack{"quartz", 3}, 0)
			}

			quartz := server.ItemStack{ID: world.ItemIDs["quartz"], Count: 3}
			v.sendCursorPrediction(t, 37, 0, 0, server.ItemStack{}, false, nil, crafterCursorEvent{37, quartz})
			v.sendCursorPrediction(t, 37, 0, 0, quartz, false, []crafterCursorEvent{{37, server.ItemStack{}}})

			command("tick freeze", "commands.tick.status.frozen")
			if err := peer.Command("setblock 8 -61 8 minecraft:redstone_block"); err != nil {
				t.Fatal(err)
			}
			v.expectCrafterProperty(t, 9, 1)
			command("execute if block 8 -60 8 minecraft:crafter[triggered=true]", "commands.execute.conditional.pass")

			stale := func(slot int16, button byte, mode int32, count int32, trigger int16) {
				t.Helper()
				t.Logf("stale gesture mode %d button %d slot %d from state %d at state %d", mode, button, slot, previous, v.state)
				v.sendPredictedClick(t, previous, slot, button, mode, server.ItemStack{}, false, nil)
				previous = v.state
				carried := namedLootStack{}
				if count > 0 {
					carried = namedLootStack{"quartz", count}
				}
				v.expectStaleCrafterSnapshot(t, slots, carried, trigger)
			}
			stale(-999, 0, 5, 3, 1)
			for _, slot := range []int16{1, 2, 6} {
				stale(slot, 1, 5, 3, 1)
			}
			slots[2], slots[6] = namedLootStack{"quartz", 1}, namedLootStack{"quartz", 1}
			delete(slots, 45)
			stale(-999, 2, 5, 1, 1)
			delete(slots, 2)
			delete(slots, 6)
			slots[45] = sticks
			stale(37, 0, 6, 3, 1)

			v.sendCursorPrediction(t, 37, 0, 0, server.ItemStack{}, false, nil, crafterCursorEvent{37, quartz})
			slots[37] = namedLootStack{"quartz", 3}
			if err := peer.Command("setblock 8 -61 8 minecraft:air"); err != nil {
				t.Fatal(err)
			}
			v.expectCrafterProperty(t, 9, 0)
			command("execute if block 8 -60 8 minecraft:crafter[triggered=false]", "commands.execute.conditional.pass")
			stale(37, 0, 6, 0, 0)
		})
	}
}

func (v *crafterMenuViewer) expectStaleCrafterSnapshot(t *testing.T, slots map[int32]namedLootStack, cursor namedLootStack, trigger int16) {
	t.Helper()
	gotFull := false
	props := []int16{0, 1, 0, 0, 0, 0, 0, 0, 0, trigger}
	var gotProps []int16
	observe := func(p conformance.Packet) {
		if p.ID == server.IDPlaySetCursorItem {
			t.Fatalf("unexpected standalone cursor packet: %x", p.Data)
		}
		r := protocol.NewPacketReader(p.Data)
		if window, err := r.VarInt(); err != nil || window != v.window {
			return
		}
		switch p.ID {
		case server.IDPlayContainerContent:
			state, a := r.VarInt()
			size, b := r.VarInt()
			t.Logf("received full state %d after %d", state, v.state)
			if a != nil || b != nil || gotFull || state != (v.state+1)&32767 || size != 46 {
				t.Fatalf("unexpected full menu state %d after %d, size %d", state, v.state, size)
			}
			for i := int32(0); i < size; i++ {
				if got := readCrafterWireStack(t, r); got != slots[i] {
					t.Fatalf("full menu slot %d is %v, want %v", i, got, slots[i])
				}
			}
			if got := readCrafterWireStack(t, r); got != cursor || r.Remaining() != 0 {
				t.Fatalf("full menu cursor is %v, want %v", got, cursor)
			}
			v.state, gotFull = state, true
		case server.IDPlayContainerSlot:
			t.Fatalf("unexpected standalone slot packet: %x", p.Data)
		case server.IDPlayContainerProperty:
			index, a := r.Short()
			value, b := r.Short()
			if a != nil || b != nil || !gotFull || int(index) != len(gotProps) || r.Remaining() != 0 {
				t.Fatalf("unexpected crafter property %d=%d after %v", index, value, gotProps)
			}
			gotProps = append(gotProps, value)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := v.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		observe(p)
		return gotFull
	}); err != nil {
		t.Fatalf("missing full crafter snapshot: %v", err)
	}
	for _, p := range capturePlayCommand(t, v.peer, "version", server.IDPlayContainerContent,
		server.IDPlayContainerSlot, server.IDPlaySetCursorItem, server.IDPlayContainerProperty) {
		observe(p)
	}
	if !gotFull || !slices.Equal(gotProps, props) {
		t.Fatalf("full menu present=%t with properties %v, want one full menu and %v", gotFull, gotProps, props)
	}
}

func (v *crafterMenuViewer) sendCursorPrediction(t *testing.T, slot int16, button byte, mode int32, prediction server.ItemStack, hasPatch bool, want []crafterCursorEvent, predictions ...crafterCursorEvent) {
	t.Helper()
	v.sendPredictedClick(t, v.state, slot, button, mode, prediction, hasPatch, predictions)
	v.expectCursorEvents(t, want)
}

func (v *crafterMenuViewer) sendPredictedClick(t *testing.T, state int32, slot int16, button byte, mode int32, prediction server.ItemStack, hasPatch bool, predictions []crafterCursorEvent) {
	t.Helper()
	var click protocol.Buffer
	click.VarInt(v.window)
	click.VarInt(state)
	click.Short(slot)
	click.Byte(button)
	click.VarInt(mode)
	click.VarInt(int32(len(predictions)))
	for _, predicted := range predictions {
		click.Short(predicted.slot)
		writeCrafterHashedSlot(&click, predicted.stack, false)
	}
	writeCrafterHashedSlot(&click, prediction, hasPatch)
	sendChatWirePacket(t, v.peer, server.IDPlayClickContainerSB, click.Bytes())
}

func writeCrafterHashedSlot(click *protocol.Buffer, prediction server.ItemStack, hasPatch bool) {
	click.Bool(!prediction.Empty())
	if !prediction.Empty() {
		click.VarInt(prediction.ID)
		click.VarInt(prediction.Count)
		if hasPatch {
			click.VarInt(1)
			click.VarInt(3) // minecraft:damage
			click.Int(0)
		} else {
			click.VarInt(0)
		}
		click.VarInt(0)
	}
}

type crafterCursorEvent struct {
	slot  int16
	stack server.ItemStack
}

func (v *crafterMenuViewer) expectCursorEvents(t *testing.T, want []crafterCursorEvent) {
	t.Helper()
	var got []crafterCursorEvent
	observe := func(p conformance.Packet) {
		r := protocol.NewPacketReader(p.Data)
		slot := int16(-1)
		switch p.ID {
		case server.IDPlayContainerContent:
			if id, err := r.VarInt(); err == nil && id == v.window {
				t.Fatalf("unexpected full window update: %x", p.Data)
			}
			return
		case server.IDPlayContainerSlot:
			id, err := r.VarInt()
			if err != nil || id != v.window {
				return
			}
			state, a := r.VarInt()
			index, b := r.Short()
			if a != nil || b != nil || state != v.state+1 {
				t.Fatalf("slot update after state %d: %x", v.state, p.Data)
			}
			v.state, slot = state, index
		case server.IDPlaySetCursorItem:
		default:
			return
		}
		stack, err := readSlotBB(r)
		if err != nil || r.Remaining() != 0 {
			t.Fatalf("invalid slot or cursor update %x: %v", p.Data, err)
		}
		got = append(got, crafterCursorEvent{slot, stack})
	}
	ids := []int32{server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem}
	for _, p := range capturePlayCommand(t, v.peer, "version", ids...) {
		observe(p)
	}
	if len(got) < len(want) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if _, err := v.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
			observe(p)
			return len(got) >= len(want)
		}); err != nil {
			t.Fatalf("cursor synchronization produced %v, want %v: %v", got, want, err)
		}
		for _, p := range capturePlayCommand(t, v.peer, "version", ids...) {
			observe(p)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cursor synchronization produced %v, want %v", got, want)
	}
}
