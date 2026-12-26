//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCreativeStorageComponentsParity(t *testing.T) {
	cases := []struct {
		id          int32
		input, want map[string]any
	}{
		{80, map[string]any{"loot_table": "minecraft:chests/simple_dungeon"}, nil},
		{80, map[string]any{"loot_table": "demo:table", "seed": int64(0)}, map[string]any{"loot_table": "demo:table"}},
		{80, map[string]any{"loot_table": "foo", "seed": int64(-31)}, map[string]any{"loot_table": "minecraft:foo", "seed": int64(-31)}},
		{80, map[string]any{"loot_table": "demo:empty", "seed": int64(9223372036854775807)}, nil},
		{79, map[string]any{"items": "minecraft:stone"}, nil},
		{79, map[string]any{"items": nbt.List{Elem: nbt.TagString, Items: []any{"minecraft:stone", "minecraft:dirt"}}, "count": int32(2)}, nil},
		{79, map[string]any{"items": "minecraft:stone", "components": map[string]any{"minecraft:custom_name": "K"}}, nil},
		{79, map[string]any{}, nil},
	}
	runEntityReach(t, "PickPayload", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		item, ok := world.ItemID("barrel")
		if !ok {
			t.Fatal("barrel")
		}
		for i, x := range cases {
			m.command("clear @s")
			before := m.query(m.client.EntityID, nil)
			if inv, ok := before["Inventory"].(nbt.List); !ok || len(inv.Items) != 0 {
				t.Fatalf("case %d initial inventory %v", i, inv)
			}
			var packet, payload protocol.Buffer
			packet.Short(36)
			packet.VarInt(1)
			packet.VarInt(item)
			packet.VarInt(1)
			packet.VarInt(0)
			packet.VarInt(x.id)
			if err := nbt.WriteUnnamed(&payload, x.input); err != nil {
				t.Fatal(err)
			}
			packet.VarInt(int32(len(payload.Bytes())))
			packet.Raw(payload.Bytes())
			sendChatWirePacket(t, m.client, server.IDPlayCreativeSlotSB, packet.Bytes())
			watch := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlaySetHeldItemCB, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
					t.Fatalf("case %d unexpected packet %x %x", i, q.ID, q.Data)
				}
			}
			waitInventoryFrames(m, watch)
			after := m.query(m.client.EntityID, watch)
			if x.want == nil {
				x.want = x.input
			}
			key := "minecraft:lock"
			if x.id == 80 {
				key = "minecraft:container_loot"
			}
			want := map[string]any{"Slot": int8(0), "count": int32(1), "id": "minecraft:barrel", "components": map[string]any{key: x.want}}
			inv, ok := after["Inventory"].(nbt.List)
			if !ok || len(inv.Items) != 1 || !reflect.DeepEqual(inv.Items[0], want) || after["SelectedItemSlot"] != int32(0) {
				t.Fatalf("case %d got %#v, want %#v", i, inv, want)
			}
		}
	})
}

// The packet envelope counts bytes for a whole component. The payload
// counts positions including gaps. A placed hopper receives slots 0–4.
func TestCreativeWideContainerParity(t *testing.T) {
	runEntityReach(t, "LongBoxHand", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		m.command("setblock 1 -61 0 stone strict")
		noteUseCondition(t, m.movingBorderDriver, "if block 1 -61 0 stone")
		for i, last := range []int32{5, 26, 27, 127, 128, 254, 255} {
			m.command("clear @s")
			m.command("setblock 1 -60 0 air strict")
			noteUseCondition(t, m.movingBorderDriver, "if block 1 -60 0 air")
			var packet, body protocol.Buffer
			packet.Short(36)
			packet.VarInt(1)
			packet.VarInt(world.ItemIDs["hopper"])
			packet.VarInt(1)
			packet.VarInt(0)
			packet.VarInt(75)
			body.VarInt(last + 1)
			for slot := int32(0); slot <= last; slot++ {
				if slot != 4 && slot != last {
					body.Bool(false)
					continue
				}
				body.Bool(true)
				body.VarInt(world.ItemIDs["paper"])
				body.VarInt(3)
				body.VarInt(0)
				body.VarInt(0)
			}
			packet.VarInt(int32(len(body.Bytes())))
			packet.Raw(body.Bytes())
			watch := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlaySetHeldItemCB, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
					t.Fatalf("slot %d unexpected %x %x", last, q.ID, q.Data)
				}
			}
			sendChatWirePacket(t, m.client, server.IDPlayCreativeSlotSB, packet.Bytes())
			waitInventoryFrames(m, watch)
			entry := func(slot int32) any {
				return map[string]any{"slot": slot, "item": map[string]any{"id": "minecraft:paper", "count": int32(3)}}
			}
			want := nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{
				"id": "minecraft:hopper", "count": int32(1), "Slot": int8(0), "components": map[string]any{"minecraft:container": nbt.List{Elem: nbt.TagCompound, Items: []any{entry(4), entry(last)}}},
			}}}
			before := m.query(m.client.EntityID, watch)
			if !reflect.DeepEqual(before["Inventory"], want) || before["SelectedItemSlot"] != int32(0) {
				t.Fatalf("slot %d initial stack %#v", last, before["Inventory"])
			}
			sendHeldNoteHeadUse(t, m.ctx, m.client, [3]int32{1, -61, 0}, 1, [3]float32{.5, 1, .5}, int32(i+1), func(conformance.Packet) {})
			noteUseCondition(t, m.movingBorderDriver, "if block 1 -60 0 hopper")
			placed := editorBlockTag(m, [3]int32{1, -60, 0}, nil)
			contents := nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:paper", "count": int32(3), "Slot": int8(4)}}}
			if !reflect.DeepEqual(placed["Items"], contents) {
				t.Fatalf("slot %d placed %#v", last, placed)
			}
			after := m.query(m.client.EntityID, nil)
			if !reflect.DeepEqual(after["Inventory"], want) {
				t.Fatalf("slot %d changed held contents %#v", last, after["Inventory"])
			}
		}
	})
}

func TestCreativeContainerDefaultsParity(t *testing.T) {
	runEntityReach(t, "BoxTypes", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		for _, test := range []struct {
			name     string
			implicit bool
		}{{"barrel", true}, {"stone", false}, {"hopper", true}, {"campfire", true}, {"chiseled_bookshelf", true}, {"copper_chest", false}, {"shulker_box", true}, {"red_shulker_box", true}, {"oak_shelf", true}, {"paper", false}, {"chest_minecart", false}, {"decorated_pot", true}} {
			name := test.name
			for _, size := range []int32{0, 3, -1} {
				m.command("clear @s")
				var packet protocol.Buffer
				packet.Short(36)
				packet.VarInt(1)
				packet.VarInt(world.ItemIDs[name])
				if size < 0 {
					packet.VarInt(0)
					packet.VarInt(1)
					packet.VarInt(75)
				} else {
					packet.VarInt(1)
					packet.VarInt(0)
					packet.VarInt(75)
					packet.VarInt(1 + size)
					packet.VarInt(size)
					for range size {
						packet.Bool(false)
					}
				}
				watch := func(q conformance.Packet) {
					switch q.ID {
					case server.IDPlaySetHeldItemCB, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
						t.Fatalf("packet %s %d %x %x", name, size, q.ID, q.Data)
					}
				}
				sendChatWirePacket(t, m.client, server.IDPlayCreativeSlotSB, packet.Bytes())
				waitInventoryFrames(m, watch)
				before := m.query(m.client.EntityID, watch)
				item := map[string]any{"Slot": int8(0), "count": int32(1), "id": "minecraft:" + name}
				// Three vacant positions remain explicit on the wire and save as
				// an empty list. A list of length zero equals the default on some items.
				switch {
				case size < 0 && test.implicit:
					item["components"] = map[string]any{"!minecraft:container": map[string]any{}}
				case size > 0 || (size == 0 && !test.implicit):
					item["components"] = map[string]any{"minecraft:container": nbt.List{Elem: nbt.TagEnd, Items: []any{}}}
				}
				want := nbt.List{Elem: nbt.TagCompound, Items: []any{item}}
				if before["SelectedItemSlot"] != int32(0) || !reflect.DeepEqual(before["Inventory"], want) {
					t.Fatalf("%s length %d got %#v, want %#v", name, size, before["Inventory"], want)
				}
			}
		}
	})
}

func TestCreativeContainerWidthParity(t *testing.T) {
	runEntityReach(t, "BoxWidth", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		// Hash the entity tag and the complete returned stack separately from
		// any command feedback. Only the slot bytes carry trailing empty positions.
		sum := sha256.New()
		for _, name := range []string{"barrel", "stone", "copper_chest"} {
			for _, size := range []int32{-1, 0, 1, 3, 27, 28, 128, 256} {
				for _, filled := range []bool{false, true} {
					if filled && size < 3 {
						continue
					}
					m.command("clear @s")
					var packet protocol.Buffer
					packet.Short(36)
					packet.VarInt(1)
					packet.VarInt(world.ItemIDs[name])
					if size < 0 {
						packet.VarInt(0)
						packet.VarInt(1)
						packet.VarInt(75)
					} else {
						packet.VarInt(1)
						packet.VarInt(0)
						packet.VarInt(75)
						var contents protocol.Buffer
						contents.VarInt(size)
						for i := range size {
							present := filled && i == 1
							contents.Bool(present)
							if present {
								contents.VarInt(world.ItemIDs["paper"])
								contents.VarInt(2)
								contents.VarInt(0)
								contents.VarInt(0)
							}
						}
						packet.VarInt(int32(len(contents.Bytes())))
						packet.Raw(contents.Bytes())
					}
					watch := func(q conformance.Packet) {
						switch q.ID {
						case server.IDPlaySetHeldItemCB, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
							t.Fatalf("packet %s %d %x %x", name, size, q.ID, q.Data)
						}
					}
					sendChatWirePacket(t, m.client, server.IDPlayCreativeSlotSB, packet.Bytes())
					waitInventoryFrames(m, watch)
					before := m.query(m.client.EntityID, watch)
					fmt.Fprintf(sum, "%s %d %v %v\n", name, size, filled, before["Inventory"])
					if err := m.client.Command("item replace entity @s hotbar.1 from entity @s hotbar.0"); err != nil {
						t.Fatal(err)
					}
					copies := 0
					copySlot := func(q conformance.Packet) {
						if q.ID == server.IDPlayContainerSlot {
							r := protocol.NewPacketReader(q.Data)
							_, _ = r.VarInt()
							_, _ = r.VarInt()
							slot, _ := r.Short()
							copies++
							if slot != 37 {
								t.Fatalf("copied to slot %d", slot)
							}
							fmt.Fprintf(sum, "%s %d %v %d=%x\n", name, size, filled, slot, q.Data[len(q.Data)-r.Remaining():])
						}
					}
					if err := compactSaveFence(m.ctx, m.client, fmt.Sprintf("copy-%s-%d-%v", name, size, filled), copySlot); err != nil {
						t.Fatal(err)
					}
					m.query(m.client.EntityID, copySlot)
					if copies != 1 {
						t.Fatalf("%s length %d occupied %v got %d updates", name, size, filled, copies)
					}
				}
			}
		}
		if got := fmt.Sprintf("%x", sum.Sum(nil)); got != "d7d431fc3f34b03c836d234ed511ffe229e839a290dedb453fc0dc8128542bf5" {
			t.Fatalf("creative list and copy digest %s", got)
		}
	})
}
