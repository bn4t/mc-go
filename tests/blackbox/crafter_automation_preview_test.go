//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCrafterAutomatedPreviewWireParity(t *testing.T) {
	const actor = "CrafterPower"
	viewerNames := []string{"CrafterWest", "CrafterEast"}
	operators := append([]string{actor}, viewerNames...)
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(operators...)}, func(s *server.Server) {
			s.WorldDir = goWorld
			for _, operator := range operators {
				s.SetOpLevel(operator, 4)
			}
		})
	defer targets.cleanup()

	for _, target := range []struct{ name, addr, dir string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			owner := openChatTestPeer(t, target.addr, actor)
			defer owner.Close()
			d := &movingBorderDriver{t: t, ctx: t.Context(), client: owner}
			command := func(cmd, key string) {
				t.Helper()
				movingBorderReply(t, d.command(cmd), key)
			}
			command("tp @s 8.5 -60 11.5", "commands.teleport.success.location.single")
			command("setblock 8 -60 7 minecraft:chest", "commands.setblock.success")
			command(`setblock 8 -60 8 minecraft:crafter[orientation=north_up]{Items:[{Slot:0b,id:"minecraft:oak_planks",count:2},{Slot:3b,id:"minecraft:oak_planks",count:2}]}`,
				"commands.setblock.success")

			var viewers []*crafterMenuViewer
			for i, name := range viewerNames {
				peer := openChatTestPeer(t, target.addr, name)
				defer peer.Close()
				x := float64(7+i*2) + .5
				movingBorderReply(t, capturePlayCommand(t, peer, fmt.Sprintf("tp @s %.1f -60 10.5", x)), "commands.teleport.success.location.single")
				if err := peer.Move(x, -60, 10.5, 180, 15, true); err != nil {
					t.Fatal(err)
				}
				viewers = append(viewers, openCrafterMenuViewer(t, peer, map[int32]namedLootStack{
					0: {"oak_planks", 2}, 3: {"oak_planks", 2}, 45: {"stick", 4},
				}))
			}
			command("tick freeze", "commands.tick.status.frozen")

			checkStorage := func(grid map[int8]namedLootStack, output int32) map[[3]int]map[string]any {
				t.Helper()
				command("save-all flush", "commands.save.success")
				records := zeroLootBlockEntities(t, target.dir)
				cargo := map[int8]namedLootStack{}
				if output > 0 {
					cargo[0] = namedLootStack{"stick", output}
				}
				for _, loc := range []struct {
					z    int
					id   string
					want map[int8]namedLootStack
				}{
					{8, "minecraft:crafter", grid},
					{7, "minecraft:chest", cargo},
				} {
					be := records[[3]int{8, -60, loc.z}]
					if be["id"] != loc.id {
						t.Fatalf("saved block at z=%d = %#v, want %s", loc.z, be, loc.id)
					}
					if len(loc.want) == 0 {
						if items, ok := be["Items"].(nbt.List); !ok || len(items.Items) != 0 {
							t.Fatalf("saved inventory at z=%d should be empty: %#v", loc.z, be["Items"])
						}
					} else {
						checkSavedLootSlots(t, be["Items"], loc.want)
					}
				}
				return records
			}
			verticalPlanks := func(count int32) map[int8]namedLootStack {
				if count == 0 {
					return nil
				}
				return map[int8]namedLootStack{0: {"oak_planks", count}, 3: {"oak_planks", count}}
			}
			checkStorage(verticalPlanks(2), 0)
			for pulse := int32(1); pulse <= 2; pulse++ {
				t.Logf("power pulse %d", pulse)
				command("setblock 8 -61 8 minecraft:redstone_block", "commands.setblock.success")
				command("execute if block 8 -60 8 minecraft:crafter[triggered=true]", "commands.execute.conditional.pass")
				start := d.age()
				d.step(start, 3)
				checkStorage(verticalPlanks(3-pulse), (pulse-1)*4)
				for _, viewer := range viewers {
					viewer.expectDeltas(t, nil)
				}
				d.step(start+3, 1)
				want := []crafterSlotDelta{
					{0, namedLootStack{"oak_planks", 2 - pulse}}, {3, namedLootStack{"oak_planks", 2 - pulse}},
				}
				if pulse == 2 {
					want = []crafterSlotDelta{{0, namedLootStack{}}, {3, namedLootStack{}}, {45, namedLootStack{}}}
				}
				for _, viewer := range viewers {
					viewer.expectDeltas(t, want)
				}
				checkStorage(verticalPlanks(2-pulse), pulse*4)
				command("setblock 8 -61 8 minecraft:air", "commands.setblock.success")
				command("execute if block 8 -60 8 minecraft:crafter[triggered=false]", "commands.execute.conditional.pass")
			}

			setSlotEnabled := func(slot int16, enabled bool) {
				t.Helper()
				var change protocol.Buffer
				change.VarInt(int32(slot))
				change.VarInt(viewers[0].window)
				change.Bool(enabled)
				sendChatWirePacket(t, viewers[0].peer, server.IDPlayContainerSlotStateChangedSB, change.Bytes())
				for _, viewer := range viewers {
					viewer.expectSlotState(t, slot, enabled)
				}
			}
			setSlotEnabled(0, false)
			command("item replace block 8 -60 8 container.4 with minecraft:oak_planks", "commands.item.block.set.success")
			for _, viewer := range viewers {
				viewer.expectDeltas(t, []crafterSlotDelta{
					{4, namedLootStack{"oak_planks", 1}}, {45, namedLootStack{"oak_button", 1}},
				})
			}
			command(`setblock 8 -59 8 minecraft:hopper[facing=down,enabled=true]{TransferCooldown:0,Items:[{Slot:0b,id:"minecraft:oak_planks",count:1}]}`,
				"commands.setblock.success")
			command("execute if block 8 -59 8 minecraft:hopper[facing=down,enabled=true]", "commands.execute.conditional.pass")
			hopperPos := [3]int{8, -59, 8}
			records := checkStorage(map[int8]namedLootStack{4: {"oak_planks", 1}}, 8)
			disabled, ok := records[[3]int{8, -60, 8}]["disabled_slots"].([]int32)
			if !ok || !slices.Equal(disabled, []int32{0}) {
				t.Fatalf("saved crafter disabled slots = %v, want slot 0 disabled", disabled)
			}
			before := records[hopperPos]
			if before["id"] != "minecraft:hopper" || before["TransferCooldown"] != int32(0) {
				t.Fatalf("hopper precondition = %#v, want an enabled hopper ready to transfer", before)
			}
			checkSavedLootSlots(t, before["Items"], map[int8]namedLootStack{0: {"oak_planks", 1}})
			for _, viewer := range viewers {
				viewer.expectDeltas(t, nil)
			}
			d.step(d.age(), 1)
			for _, viewer := range viewers {
				viewer.expectDeltas(t, []crafterSlotDelta{
					{1, namedLootStack{"oak_planks", 1}}, {45, namedLootStack{"stick", 4}},
				})
			}
			after := checkStorage(map[int8]namedLootStack{1: {"oak_planks", 1}, 4: {"oak_planks", 1}}, 8)[hopperPos]
			items, ok := after["Items"].(nbt.List)
			if after["id"] != "minecraft:hopper" || !ok || len(items.Items) != 0 {
				t.Fatalf("hopper after transfer = %#v, want an empty hopper", after)
			}

			command("setblock 8 -59 8 minecraft:air", "commands.setblock.success")
			command("item replace block 8 -60 8 container.1 with minecraft:air", "commands.item.block.set.success")
			for _, viewer := range viewers {
				viewer.expectDeltas(t, []crafterSlotDelta{{1, namedLootStack{}}, {45, namedLootStack{"oak_button", 1}}})
			}
			command(`setblock 7 -60 8 minecraft:dropper[facing=east]{Items:[{Slot:0b,id:"minecraft:oak_planks",count:2}]}`,
				"commands.setblock.success")
			command("execute if block 7 -60 8 minecraft:dropper[facing=east,triggered=false]", "commands.execute.conditional.pass")
			dropperPos := [3]int{7, -60, 8}
			checkDropper := func(grid map[int8]namedLootStack, count int32) {
				t.Helper()
				saved := checkStorage(grid, 8)[dropperPos]
				if saved["id"] != "minecraft:dropper" {
					t.Fatalf("dropper save = %#v", saved)
				}
				if count > 0 {
					checkSavedLootSlots(t, saved["Items"], map[int8]namedLootStack{0: {"oak_planks", count}})
				} else if items, ok := saved["Items"].(nbt.List); !ok || len(items.Items) != 0 {
					t.Fatalf("dropper should be empty: %#v", saved["Items"])
				}
			}
			armDropper := func() int64 {
				t.Helper()
				command("setblock 7 -61 8 minecraft:redstone_block", "commands.setblock.success")
				command("execute if block 7 -60 8 minecraft:dropper[triggered=true]", "commands.execute.conditional.pass")
				return d.age()
			}
			releaseDropper := func() {
				t.Helper()
				command("setblock 7 -61 8 minecraft:air", "commands.setblock.success")
				command("execute if block 7 -60 8 minecraft:dropper[triggered=false]", "commands.execute.conditional.pass")
			}
			start := armDropper()
			d.step(start, 3)
			checkDropper(map[int8]namedLootStack{4: {"oak_planks", 1}}, 2)
			for _, viewer := range viewers {
				viewer.expectDeltas(t, nil)
			}
			d.step(start+3, 1)
			for _, viewer := range viewers {
				viewer.expectDeltas(t, []crafterSlotDelta{{1, namedLootStack{"oak_planks", 1}}, {45, namedLootStack{"stick", 4}}})
			}
			checkDropper(map[int8]namedLootStack{1: {"oak_planks", 1}, 4: {"oak_planks", 1}}, 1)
			releaseDropper()

			for _, slot := range []int16{2, 3, 5, 6, 7, 8} {
				setSlotEnabled(slot, false)
			}
			full := map[int8]namedLootStack{1: {"oak_planks", 64}, 4: {"oak_planks", 64}}
			for _, slot := range []int16{1, 4} {
				command(fmt.Sprintf("item replace block 8 -60 8 container.%d with minecraft:oak_planks 64", slot), "commands.item.block.set.success")
				for _, viewer := range viewers {
					viewer.expectDeltas(t, []crafterSlotDelta{{slot, full[int8(slot)]}})
				}
			}
			checkDropper(full, 1)
			d.step(armDropper(), 4)
			checkDropper(full, 1)
			for _, viewer := range viewers {
				viewer.expectDeltas(t, nil)
			}
			releaseDropper()
			setSlotEnabled(2, true)
			d.step(armDropper(), 4)
			for _, viewer := range viewers {
				viewer.expectDeltas(t, []crafterSlotDelta{{2, namedLootStack{"oak_planks", 1}}, {45, namedLootStack{}}})
			}
			full[2] = namedLootStack{"oak_planks", 1}
			checkDropper(full, 0)
		})
	}
}

type crafterMenuViewer struct {
	peer          *conformance.PlayClient
	window, state int32
	cursor        namedLootStack
}

type crafterSlotDelta struct {
	slot  int16
	stack namedLootStack
}

func (v *crafterMenuViewer) expectSlotState(t *testing.T, slot int16, enabled bool) {
	t.Helper()
	want := int16(1)
	if enabled {
		want = 0
	}
	v.expectCrafterProperty(t, slot, want)
}

func (v *crafterMenuViewer) expectCrafterProperty(t *testing.T, property, want int16) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := v.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		if p.ID != server.IDPlayContainerProperty {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		id, a := r.VarInt()
		prop, b := r.Short()
		value, c := r.Short()
		return a == nil && b == nil && c == nil && r.Remaining() == 0 && id == v.window && prop == property && value == want
	}); err != nil {
		t.Fatalf("%s did not observe crafter property %d=%d: %v", v.peer.Username(), property, want, err)
	}
}

func openCrafterMenuViewer(t *testing.T, peer *conformance.PlayClient, want map[int32]namedLootStack) *crafterMenuViewer {
	t.Helper()
	return openBlockMenuViewer(t, peer, 7, 46, want)
}

func openBlockMenuViewer(t *testing.T, peer *conformance.PlayClient, menuKind, menuSize int32, want map[int32]namedLootStack) *crafterMenuViewer {
	t.Helper()
	v := &crafterMenuViewer{peer: peer}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	observe := func(p conformance.Packet) {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayOpenScreen:
			id, a := r.VarInt()
			kind, b := r.VarInt()
			if a != nil || b != nil || id <= 0 || kind != menuKind {
				t.Fatalf("%s invalid opening for menu %d: %x", peer.Username(), menuKind, p.Data)
			}
			v.window = id
		case server.IDPlayContainerContent:
			id, err := r.VarInt()
			if err != nil || id == 0 || id != v.window {
				return
			}
			state, a := r.VarInt()
			size, b := r.VarInt()
			if a != nil || b != nil || state != 1 || size != menuSize {
				t.Fatalf("%s invalid menu content state %d size %d, want size %d", peer.Username(), state, size, menuSize)
			}
			got := make(map[int32]namedLootStack)
			for i := int32(0); i < size; i++ {
				if stack := readCrafterWireStack(t, r); stack.count > 0 {
					got[i] = stack
				}
			}
			if readCrafterWireStack(t, r).count != 0 || r.Remaining() != 0 || !maps.Equal(got, want) {
				t.Fatalf("%s initial menu slots %v, want %v with no cursor", peer.Username(), got, want)
			}
			v.state = state
		}
	}
	sendHeldNoteHeadUse(t, ctx, peer, [3]int32{8, -60, 8}, 3, [3]float32{.5, .5, 1}, 1, observe)
	if v.state == 0 {
		if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
			observe(p)
			return v.state != 0
		}); err != nil {
			t.Fatalf("%s missing initial menu %d: %v", peer.Username(), menuKind, err)
		}
	}
	return v
}

func (v *crafterMenuViewer) expectDeltas(t *testing.T, want []crafterSlotDelta) {
	t.Helper()
	v.expectState(t, want, namedLootStack{})
}

func (v *crafterMenuViewer) expectState(t *testing.T, want []crafterSlotDelta, cursor namedLootStack) {
	t.Helper()
	previous := v.cursor
	var got []crafterSlotDelta
	observe := func(p conformance.Packet) {
		if p.ID == server.IDPlaySetCursorItem {
			r := protocol.NewPacketReader(p.Data)
			stack := readCrafterWireStack(t, r)
			if (stack != cursor && stack != previous) || r.Remaining() != 0 {
				t.Fatalf("%s crafter cursor update = %v, want %v: %x", v.peer.Username(), stack, cursor, p.Data)
			}
			if stack != cursor {
				t.Logf("%s saw previous cursor %v before settling to %v", v.peer.Username(), previous, cursor)
			}
			v.cursor = stack
			return
		}
		if p.ID != server.IDPlayContainerSlot && p.ID != server.IDPlayContainerContent {
			return
		}
		r := protocol.NewPacketReader(p.Data)
		id, err := r.VarInt()
		if err != nil || id != v.window {
			return
		}
		if p.ID == server.IDPlayContainerContent {
			t.Fatalf("%s unexpected full crafter update: %x", v.peer.Username(), p.Data)
		}
		state, a := r.VarInt()
		index, b := r.Short()
		stack := readCrafterWireStack(t, r)
		if a != nil || b != nil || state != v.state+1 || r.Remaining() != 0 {
			t.Fatalf("%s invalid crafter delta after state %d: %x", v.peer.Username(), v.state, p.Data)
		}
		v.state = state
		got = append(got, crafterSlotDelta{index, stack})
	}
	if len(want) > 0 || v.cursor != cursor {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if _, err := v.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
			observe(p)
			return len(got) >= len(want) && v.cursor == cursor
		}); err != nil {
			t.Fatalf("%s crafter deltas %v, want %v: %v", v.peer.Username(), got, want, err)
		}
	}
	for _, p := range capturePlayCommand(t, v.peer, "version", server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem) {
		observe(p)
	}
	if !slices.Equal(got, want) || v.cursor != cursor {
		t.Fatalf("%s crafter deltas %v and cursor %v, want %v and %v", v.peer.Username(), got, v.cursor, want, cursor)
	}
}
