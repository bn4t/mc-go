//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// A decorated map can point to absent saved data. The item itself still
// crosses container updates, inventory queries and predicted clicks.
func TestExplorerMapComponentParity(t *testing.T) {
	runEntityReach(t, "TargetPatch", func(m *entityReachProbe) {
		t, c := m.t, m.client
		v := newPlayerCraftMover(m)
		const spec = `filled_map[map_id=0,map_decorations={"+":{type:"minecraft:village_savanna",x:-1056.0d,z:-1568.0d,rotation:180.0f}},map_color=10066329,item_name={translate:"filled_map.village_savanna"}]`
		if err := c.Command("item replace entity @s hotbar.0 with " + spec); err != nil {
			t.Fatal(err)
		}
		var slots [][]byte
		player := m.query(c.EntityID, func(pkt conformance.Packet) {
			if pkt.ID == server.IDPlayContainerSlot {
				slots = append(slots, bytes.Clone(pkt.Data))
			}
		})
		want, err := hex.DecodeString("0002002401ed0804002e002f0a0a00012b050008726f746174696f6e4334000006000178c0908000000000000600017ac0988000000000000800047479706500196d696e6563726166743a76696c6c6167655f736176616e6e6100002d00999999090a0800097472616e736c617465001a66696c6c65645f6d61702e76696c6c6167655f736176616e6e6100")
		if err != nil {
			t.Fatal(err)
		}
		if len(slots) != 1 || !bytes.Equal(want, slots[0]) {
			t.Fatalf("slot %x, want %x", slots, want)
		}
		check := func(p map[string]any) {
			t.Helper()
			inv, _ := p["Inventory"].(nbt.List)
			if len(inv.Items) != 1 {
				t.Fatalf("inventory %#v", inv)
			}
			entry, _ := inv.Items[0].(map[string]any)
			want := map[string]any{
				"minecraft:map_id":          int32(0),
				"minecraft:map_color":       int32(10066329),
				"minecraft:item_name":       map[string]any{"translate": "filled_map.village_savanna"},
				"minecraft:map_decorations": map[string]any{"+": map[string]any{"type": "minecraft:village_savanna", "x": float64(-1056), "z": float64(-1568), "rotation": float32(180)}},
			}
			if entry["Slot"] != int8(0) || entry["id"] != "minecraft:filled_map" || !reflect.DeepEqual(entry["components"], want) {
				t.Fatalf("saved explorer item %#v", entry)
			}
		}
		check(player)
		v.state++
		v.checkComponentTransfer("filled_map", []predictedComponent{{46, -2146075228}, {47, -80648640}, {45, 1022704189}, {9, 341573858}})
		check(m.query(c.EntityID, nil))
		for i, tc := range []struct {
			spec, wire string
			color      int32
		}{
			{"map_color=0,map_decorations={}", "0003002401ed0801002d00000000", 0},
			{"map_color=-1", "0004002401ed0801002dffffffff", -1},
		} {
			if err := c.Command("item replace entity @s hotbar.0 with filled_map[" + tc.spec + "]"); err != nil {
				t.Fatal(err)
			}
			slots = nil
			state := m.query(c.EntityID, func(pkt conformance.Packet) {
				if pkt.ID == server.IDPlayContainerSlot {
					slots = append(slots, bytes.Clone(pkt.Data))
				}
			})
			if len(slots) != 1 || hex.EncodeToString(slots[0]) != tc.wire {
				t.Fatalf("case %d expected %s got %x", i, tc.wire, slots)
			}
			inv, _ := state["Inventory"].(nbt.List)
			if len(inv.Items) != 1 {
				t.Fatalf("case %d inventory %#v", i, inv)
			}
			entry, _ := inv.Items[0].(map[string]any)
			if !reflect.DeepEqual(entry["components"], map[string]any{"minecraft:map_color": tc.color}) {
				t.Fatalf("case %d color %#v", i, entry)
			}
		}
	})
}
