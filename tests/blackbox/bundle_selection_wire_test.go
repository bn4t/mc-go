//go:build blackbox

package blackbox

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerBundleSelectionWireParity(t *testing.T) {
	runEntityReach(t, "PlayerBundle", func(m *entityReachProbe) { checkBundleSelection(m, false) })
}

func TestChestBundleSelectionWireParity(t *testing.T) {
	runEntityReach(t, "ChestBundle", func(m *entityReachProbe) { checkBundleSelection(m, true) })
}

func expectedBundleStack(t *testing.T, name string, items ...server.ItemStack) server.ItemStack {
	t.Helper()
	it := server.ItemStack{ID: world.ItemIDs[name], Count: 1}
	if len(items) != 0 {
		data, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		it.Bundle = string(data)
	}
	return it
}

func openBundleChest(m *entityReachProbe, slots map[int32]server.ItemStack) *crafterMenuViewer {
	t, c := m.t, m.client
	t.Helper()
	w := &staleCollectWire{t: t}
	sendHeldNoteHeadUse(t, m.ctx, c, [3]int32{1, -60, 0}, 1, [3]float32{.5, .875, .5}, 103, w.read)
	m.query(c.EntityID, w.read)
	if w.menu != 2 || w.window <= 0 || len(w.fullStates) != 1 || w.cursor != "-" {
		t.Fatal(w.events)
	}
	for i, got := range w.slots {
		if got != stackKey(slots[int32(i)]) {
			t.Fatalf("initial chest slot %d=%s", i, got)
		}
	}
	return &crafterMenuViewer{peer: c, window: w.window, state: w.state}
}

func checkBundleSelection(m *entityReachProbe, chest bool) {
	t, c := m.t, m.client
	v := &crafterMenuViewer{peer: c}
	size, first := int32(46), int16(37)
	if chest {
		size, first = 63, 0
		movingBorderReply(t, m.command("setblock 1 -60 0 chest"), "commands.setblock.success")
	}
	children := []server.ItemStack{
		{ID: world.ItemIDs["stone"], Count: 4},
		{ID: world.ItemIDs["dirt"], Count: 3},
		{ID: world.ItemIDs["sand"], Count: 2},
	}
	bundle := func(items []server.ItemStack) server.ItemStack {
		return expectedBundleStack(t, "blue_bundle", items...)
	}
	const stack = `minecraft:blue_bundle[bundle_contents=[{id:"minecraft:stone",count:4},{id:"minecraft:dirt",count:3},{id:"minecraft:sand",count:2}]]`
	cases := []struct {
		label          string
		indices        []int32
		want           int
		predict, stale bool
	}{
		{"stale-selected", []int32{1}, 1, false, true},
		{"last", []int32{2}, 2, false, false},
		{"toggle", []int32{1, 1}, 0, true, false},
		{"clear", []int32{1, -1}, 0, false, false},
		{"past-end", []int32{1, 3}, 0, true, false},
		{"first", []int32{2, 0}, 0, false, false},
		{"maximum", []int32{2, math.MaxInt32}, 0, true, false},
		{"change", []int32{1, 2}, 2, true, true},
	}
	slots := map[int32]server.ItemStack{}
	for i := range cases {
		slot := int32(first) + int32(i)
		slots[slot] = bundle(children)
		if chest {
			movingBorderReply(t, m.command(fmt.Sprintf("item replace block 1 -60 0 container.%d with %s", slot, stack)), "commands.item.block.set.success")
		} else {
			movingBorderReply(t, m.command(fmt.Sprintf("item replace entity @s hotbar.%d with %s", i+1, stack)), "commands.item.entity.set.success.single")
		}
	}
	empty := server.ItemStack{}
	if chest {
		v = openBundleChest(m, slots)
	} else {
		v.stalePlayerPickup(t, 9, empty, slots)
	}
	check := func(label string, cursor server.ItemStack, want ...string) {
		t.Helper()
		checkBundleReply(m, v, size, slots, label, cursor, want...)
	}
	selectItem := func(slot, index int32) {
		var b protocol.Buffer
		b.VarInt(slot)
		b.VarInt(index)
		sendChatWirePacket(t, c, server.IDPlayBundleItemSelectedSB, b.Bytes())
	}
	for i, tc := range cases {
		slot := first + int16(i)
		for _, index := range tc.indices {
			selectItem(int32(slot), index)
		}
		for _, bad := range []int32{-1, -999, size, math.MinInt32, math.MaxInt32} {
			selectItem(bad, 0)
		}
		check(tc.label+" select", empty)
		item := children[tc.want]
		predicted := empty
		if tc.predict {
			predicted = item
		}
		state := v.state
		changed := fmt.Sprintf("slot%d", slot)
		want := []string{changed}
		if !tc.predict {
			want = append(want, "cursor")
		}
		if tc.stale {
			state = (state - 1) & 32767
			want = []string{"full"}
		}
		var predictions []crafterCursorEvent
		if tc.label == "last" {
			predictions = []crafterCursorEvent{{23, children[0]}, {17, children[1]}}
			want = []string{"slot17", "slot23", changed, "cursor"}
			if chest {
				want = []string{changed, "slot17", "slot23", "cursor"}
			}
		}
		if !chest {
			want = append([]string{"slot0"}, want...)
		}
		v.sendPredictedClick(t, state, slot, 1, 0, predicted, false, predictions)
		left := slices.Delete(slices.Clone(children), tc.want, tc.want+1)
		slots[int32(slot)] = bundle(left)
		check(tc.label+" extract", item, want...)
		v.sendPredictedClick(t, v.state, slot, 0, 0, empty, false, nil)
		slots[int32(slot)] = bundle(append([]server.ItemStack{item}, left...))
		if chest {
			check(tc.label+" insert", empty, changed)
		} else {
			check(tc.label+" insert", empty, "slot0", changed)
		}
	}
}

// Observe the complete gameplay stream through a numbered query. A
// successful predicted cursor can be silent, and selection itself
// must not consume a menu revision.
func checkBundleReply(m *entityReachProbe, v *crafterMenuViewer, size int32, slots map[int32]server.ItemStack, label string, cursor server.ItemStack, want ...string) {
	t, c := m.t, m.client
	t.Helper()
	var events []string
	m.query(c.EntityID, func(p conformance.Packet) {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayContainerSlot, server.IDPlayContainerContent:
			window, err := r.VarInt()
			if err != nil || window != v.window {
				t.Fatalf("%s wrong window %d: %v", label, window, err)
			}
			if p.ID == server.IDPlayContainerContent {
				v.readDropMenuSnapshot(t, r, size, cursor, slots)
				events = append(events, "full")
				return
			}
			next, a := r.VarInt()
			slot, b := r.Short()
			item, err := readSlotBB(r)
			if a != nil || b != nil || err != nil || r.Remaining() != 0 || next != (v.state+1)&32767 || item != slots[int32(slot)] {
				t.Fatalf("%s state=%d after %d slot=%d stack=%s want %s", label, next, v.state, slot, stackKey(item), stackKey(slots[int32(slot)]))
			}
			v.state = next
			events = append(events, fmt.Sprintf("slot%d", slot))
		case server.IDPlaySetCursorItem:
			item, err := readSlotBB(r)
			if err != nil || r.Remaining() != 0 || item != cursor {
				t.Fatalf("%s cursor=%s want %s", label, stackKey(item), stackKey(cursor))
			}
			events = append(events, "cursor")
		case server.IDPlaySetPlayerInventory, server.IDPlayContainerClose:
			t.Fatalf("%s unexpected packet %#x", label, p.ID)
		}
	})
	t.Logf("%s state=%d events=%v", label, v.state, events)
	if !slices.Equal(events, want) {
		t.Errorf("%s events=%v want %v", label, events, want)
	}
}
