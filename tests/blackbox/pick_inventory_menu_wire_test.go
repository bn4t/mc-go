//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type pickMenuProbe struct {
	*entityReachProbe
	inventory map[int8]string
	selected  int32
}

func (p *pickMenuProbe) checkInventory(label string, tag map[string]any) {
	p.t.Helper()
	items, ok := tag["Inventory"].(nbt.List)
	if !ok || tag["SelectedItemSlot"] != p.selected || len(items.Items) != len(p.inventory) {
		p.t.Fatalf("%s got slot %v inventory %v, want slot %d inventory %v", label, tag["SelectedItemSlot"], items, p.selected, p.inventory)
	}
	seen := map[int8]bool{}
	for _, v := range items.Items {
		row := v.(map[string]any)
		slot := row["Slot"].(int8)
		got := fmt.Sprintf("%s %d", row["id"], row["count"])
		if seen[slot] || got != p.inventory[slot] {
			p.t.Fatalf("%s slot %d got %s want %s", label, slot, got, p.inventory[slot])
		}
		seen[slot] = true
	}
}

func (p *pickMenuProbe) replace(slot int8, item string, count int32) {
	target := fmt.Sprintf("hotbar.%d", slot)
	if slot >= 9 {
		target = fmt.Sprintf("inventory.%d", slot-9)
	}
	if err := p.client.Command(fmt.Sprintf("item replace entity @s %s with %s %d", target, item, count)); err != nil {
		p.t.Fatal(err)
	}
	name, _, _ := strings.Cut(item, "[")
	if item == "air" {
		delete(p.inventory, slot)
	} else {
		p.inventory[slot] = fmt.Sprintf("minecraft:%s %d", name, count)
	}
}

func (p *pickMenuProbe) held(slot int16) {
	var b protocol.Buffer
	b.Short(slot)
	sendChatWirePacket(p.t, p.client, server.IDPlayHeldChangeSB, b.Bytes())
	p.selected = int32(slot)
	p.query(p.client.EntityID, nil)
}

func (p *pickMenuProbe) clearItems() {
	if err := p.client.Command("clear @s"); err != nil {
		p.t.Fatal(err)
	}
	p.inventory = map[int8]string{}
}

func (p *pickMenuProbe) settle() {
	waitInventoryFrames(p.entityReachProbe, func(conformance.Packet) {})
}

func (p *pickMenuProbe) setup() {
	p.clearItems()
	p.held(0)
	p.replace(0, "dirt", 5)
	p.replace(8, "diamond_block", 2)
	p.replace(9, "gold_block", 3)
	p.replace(35, "emerald_block", 4)
	if err := p.client.Command("item replace entity @s weapon.offhand with stone 3"); err != nil {
		p.t.Fatal(err)
	}
	p.settle()
}

func (p *pickMenuProbe) openChest() {
	var started bool
	inspect := func(q conformance.Packet) {
		if q.ID == server.IDPlayContainerContent {
			r := protocol.NewPacketReader(q.Data)
			w, _ := r.VarInt()
			state, _ := r.VarInt()
			slots, _ := r.VarInt()
			if w == 1 && state == 1 && slots == 63 {
				started = true
			}
		}
	}
	sendHeldNoteHeadUse(p.t, p.ctx, p.client, [3]int32{1, -60, 0}, 1, [3]float32{.5, 1, .5}, 42, inspect)
	waitInventoryFrames(p.entityReachProbe, inspect)
	if !started {
		p.t.Fatal("missing chest contents")
	}
}

// Each window has its own state counter. Include every inventory packet
// through two measured player ticks, even if the held slot did not change.
type pickChange struct {
	window, state int32
	slot          int16
	item          string
	count         int32
}

func (p *pickMenuProbe) pick(label string, index, selected int32, changes ...pickChange) {
	t := p.t
	t.Helper()
	p.checkInventory(label+" before", p.query(p.client.EntityID, nil))
	var got []string
	watch := func(q conformance.Packet) {
		switch q.ID {
		case server.IDPlayOpenScreen, server.IDPlayContainerClose, server.IDPlaySetHeldItemCB, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect, server.IDPlayContainerSlot:
			got = append(got, fmt.Sprintf("%02x.%x", q.ID, q.Data))
		}
	}
	var b protocol.Buffer
	b.Position(2, -60, index-2)
	b.Byte(0)
	sendChatWirePacket(t, p.client, server.IDPlayPickItemFromBlockSB, b.Bytes())
	waitInventoryFrames(p.entityReachProbe, watch)
	after := p.query(p.client.EntityID, watch)
	want := []string{fmt.Sprintf("69.%02x", selected)}
	for _, c := range changes {
		var slot protocol.Buffer
		slot.VarInt(c.window)
		slot.VarInt(c.state)
		slot.Short(c.slot)
		if c.item == "" {
			slot.VarInt(0)
		} else {
			id, ok := world.ItemID(c.item)
			if !ok {
				t.Fatal(c.item)
			}
			slot.VarInt(c.count)
			slot.VarInt(id)
			slot.VarInt(0)
			slot.VarInt(0)
		}
		want = append(want, fmt.Sprintf("14.%x", slot.Bytes()))
		if c.window == 0 && c.slot >= 9 && c.slot < 45 {
			n := int8(c.slot)
			if n >= 36 {
				n -= 36
			}
			if c.item == "" {
				delete(p.inventory, n)
			} else {
				p.inventory[n] = fmt.Sprintf("minecraft:%s %d", c.item, c.count)
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s got %v, want %v", label, got, want)
	}
	p.selected = selected
	p.checkInventory(label+" after", after)
}

func runPickMenu(t *testing.T, name string, fn func(*pickMenuProbe)) {
	runEntityReach(t, name, func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		for i, b := range []string{"stone", "gold_block", "redstone_block", "diamond_block", "emerald_block"} {
			m.command(fmt.Sprintf("setblock 2 -60 %d "+b, i-2))
			noteUseCondition(t, m.movingBorderDriver, fmt.Sprintf("if block 2 -60 %d "+b, i-2))
		}
		m.command("setblock 1 -60 0 chest")
		noteUseCondition(t, m.movingBorderDriver, "if block 1 -60 0 chest")
		fn(&pickMenuProbe{entityReachProbe: m})
	})
}

func TestPickInventoryMenuParity(t *testing.T) {
	runPickMenu(t, "PickMenus", func(p *pickMenuProbe) {
		t := p.t
		slot := func(state int32, idx int16, item string, n int32) pickChange {
			return pickChange{0, state, idx, item, n}
		}
		chest := func(state int32, idx int16, item string, n int32) pickChange {
			return pickChange{1, state, idx, item, n}
		}
		for _, row := range []struct {
			mode  string
			state int32
		}{{"creative", 8}, {"survival", 27}, {"adventure", 42}, {"spectator", 57}} {
			p.command("gamemode " + row.mode)
			p.setup()
			if row.mode == "creative" {
				p.pick("creative offhand", 0, 1, slot(8, 37, "stone", 1))
				p.pick("creative main", 1, 2, slot(9, 9, "", 0), slot(10, 38, "gold_block", 3))
				p.pick("creative new", 2, 3, slot(11, 39, "redstone_block", 1))
				p.pick("creative hotbar", 3, 8)
				p.pick("creative last", 4, 4, slot(12, 35, "", 0), slot(13, 40, "emerald_block", 4))
				continue
			}
			p.pick(row.mode+" offhand", 0, 0)
			p.pick(row.mode+" main", 1, 1, slot(row.state, 9, "", 0), slot(row.state+1, 37, "gold_block", 3))
			p.pick(row.mode+" missing", 2, 1)
			p.pick(row.mode+" hotbar", 3, 8)
			p.pick(row.mode+" last", 4, 2, slot(row.state+2, 35, "", 0), slot(row.state+3, 38, "emerald_block", 4))
		}
		p.command("gamemode creative")
		p.setup()
		p.openChest()
		p.pick("new stone", 0, 1, slot(72, 37, "stone", 1), chest(2, 55, "stone", 1))
		p.pick("move gold", 1, 2, slot(73, 9, "", 0), slot(74, 38, "gold_block", 3), chest(3, 27, "", 0), chest(4, 56, "gold_block", 3))
		p.pick("new redstone", 2, 3, slot(75, 39, "redstone_block", 1), chest(5, 57, "redstone_block", 1))
		p.pick("existing diamond", 3, 8)
		p.pick("move emerald", 4, 4, slot(76, 35, "", 0), slot(77, 40, "emerald_block", 4), chest(6, 53, "", 0), chest(7, 58, "emerald_block", 4))
		sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{1})
		p.settle()
		p.pick("closed", 1, 2)
		p.setup()
		if err := p.client.Command("item replace entity @s player.cursor with diamond 4"); err != nil {
			t.Fatal(err)
		}
		id, _ := world.ItemID("diamond")
		var cursor protocol.Buffer
		cursor.VarInt(4)
		cursor.VarInt(id)
		cursor.VarInt(0)
		cursor.VarInt(0)
		ready := false
		waitInventoryFrames(p.entityReachProbe, func(q conformance.Packet) {
			if q.ID == server.IDPlaySetCursorItem && bytes.Equal(q.Data, cursor.Bytes()) {
				ready = true
			}
		})
		if !ready {
			t.Fatal("missing occupied cursor")
		}
		p.pick("occupied cursor", 2, 1, slot(91, 37, "redstone_block", 1))
		if err := p.client.Command("item replace entity @s player.cursor with air"); err != nil {
			t.Fatal(err)
		}
		p.clearItems()
		for i := int8(0); i < 9; i++ {
			p.replace(i, "dirt", int32(i+1))
		}
		p.held(7)
		p.replace(7, "iron_sword[enchantments={sharpness:1}]", 1)
		p.replace(8, "iron_sword[enchantments={sharpness:2}]", 1)
		p.settle()
		p.pick("wrap past enchantments", 0, 0, slot(110, 9, "dirt", 1), slot(111, 36, "stone", 1))
		for i := int8(9); i < 36; i++ {
			p.replace(i, "dirt", int32(i-8))
		}
		p.held(4)
		p.settle()
		p.pick("full", 2, 4, slot(138, 40, "redstone_block", 1))
	})
}

func TestPickMenuChangesParity(t *testing.T) {
	runPickMenu(t, "PickRefresh", func(p *pickMenuProbe) {
		t := p.t
		player := func(state int32, slot int16, item string, n int32) pickChange {
			return pickChange{0, state, slot, item, n}
		}
		set := func(slot, item string) {
			if err := p.client.Command("item replace entity @s " + slot + " with " + item); err != nil {
				t.Fatal(err)
			}
		}
		p.setup()
		p.openChest()
		p.pick("stone", 0, 1, player(8, 37, "stone", 1), pickChange{1, 2, 55, "stone", 1})
		p.replace(4, "emerald", 4)
		p.replace(6, "redstone", 3)
		set("weapon.offhand", "diamond 2")
		set("armor.head", "iron_helmet")
		p.settle()
		p.pick("refresh visible and hidden", 0, 1, player(9, 5, "iron_helmet", 1), player(10, 40, "emerald", 4), player(11, 42, "redstone", 3), player(12, 45, "diamond", 2))
		p.pick("same stone", 0, 1)
		p.replace(0, "gold_block", 3)
		p.replace(2, "iron_ingot", 5)
		p.replace(9, "iron_sword", 1)
		p.replace(2, "air", 1)
		set("weapon.offhand", "air")
		p.settle()
		p.pick("coalesced replacements", 2, 2, player(13, 9, "iron_sword", 1), player(14, 36, "gold_block", 3), player(15, 38, "redstone_block", 1), player(16, 45, "", 0), pickChange{1, 9, 56, "redstone_block", 1})
		p.clearItems()
		p.settle()
		p.pick("after clear", 3, 2,
			player(18, 5, "", 0), player(19, 9, "", 0), player(20, 35, "", 0), player(21, 36, "", 0), player(22, 37, "", 0),
			player(23, 38, "diamond_block", 1), player(24, 40, "", 0), player(25, 42, "", 0), player(26, 44, "", 0), pickChange{1, 18, 56, "diamond_block", 1})
		p.pick("same diamond", 3, 2)
		p.replace(3, "coal", 3)
		p.replace(14, "diamond", 1)
		p.replace(5, "copper_ingot", 1)
		p.settle()
		p.pick("selection refresh", 3, 2, player(27, 14, "diamond", 1), player(28, 39, "coal", 3), player(29, 41, "copper_ingot", 1))
		set("player.cursor", "bread 3")
		p.settle()
		p.pick("cursor", 2, 4, player(30, 40, "redstone_block", 1), pickChange{1, 22, 58, "redstone_block", 1})
		p.pick("same cursor", 2, 4)
		set("player.cursor", "air")
		p.settle()
		p.pick("cleared cursor", 2, 4)
		p.replace(11, "diamond", 1)
		p.replace(4, "stone", 6)
		p.settle()
		sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{1})
		waitInventoryFrames(p.entityReachProbe, func(q conformance.Packet) {
			switch q.ID {
			case server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory, server.IDPlayContainerContent, server.IDPlaySetCursorItem:
				t.Fatalf("unexpected close packet %x %x", q.ID, q.Data)
			}
		})
		p.pick("closed selection", 0, 4)
	})
}
