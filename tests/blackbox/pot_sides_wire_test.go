//go:build blackbox

package blackbox

import (
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPotSidesCommandsParity(t *testing.T) {
	inputs := []string{
		`decorated_pot[pot_decorations=[]]`,
		`decorated_pot[pot_decorations=["brick"]]`,
		`decorated_pot[pot_decorations=["archer_pottery_sherd"]]`,
		`decorated_pot[pot_decorations=["mourner_pottery_sherd","paper"]]`,
		`decorated_pot[pot_decorations=["brick","brick","brick"]]`,
		`decorated_pot[pot_decorations=["brick","brick","brick","brick"]]`,
		`decorated_pot[pot_decorations=["paper","stone","brick","diamond"]]`,
		`decorated_pot[pot_decorations=["air","brick","brick","brick"]]`,
		`decorated_pot[!pot_decorations]`,
		`stone[pot_decorations=[]]`,
		`stone[pot_decorations=["brick"]]`,
		`stone[pot_decorations=["archer_pottery_sherd"]]`,
		`stone[pot_decorations=["mourner_pottery_sherd","paper"]]`,
		`stone[pot_decorations=["brick","brick","brick"]]`,
		`stone[pot_decorations=["brick","brick","brick","brick"]]`,
		`stone[pot_decorations=["paper","stone","brick","diamond"]]`,
		`stone[pot_decorations=["air","brick","brick","brick"]]`,
		`stone[!pot_decorations]`,
		`stone[pot_decorations=["minecraft:archer_pottery_sherd","minecraft:brick","minecraft:brick","minecraft:brick"]]`,
		`chest[container=[{slot:0,item:{id:"decorated_pot",components:{pot_decorations:[]}}}]]`,
		`chest[container=[{slot:0,item:{id:"decorated_pot",components:{"!minecraft:pot_decorations":{}}}}]]`,
		`chest[container=[{slot:0,item:{id:"stone",components:{"!minecraft:pot_decorations":{}}}}]]`,
		`decorated_pot[pot_decorations=["minecraft:paper"],custom_name="Sides"]`,
		`decorated_pot[!pot_decorations,custom_name="Blank"]`,
		`decorated_pot[container=[],!pot_decorations]`,
		`decorated_pot[!pot_decorations,!container]`,
		`decorated_pot[!container,!pot_decorations]`,
		`decorated_pot[pot_decorations=["minecraft:brick","minecraft:brick","minecraft:brick","minecraft:brick"],custom_name="Blank"]`,
		`stone[minecraft:pot_decorations=[":brick"]]`,
		`stone[pot_decorations=[brick,brick,brick,brick]]`,
	}
	runStorageCommandCases(t, "PotSides", inputs, "e3471b338586f3e8a3056f84fc205ad668709fe1f681a1a48bd5e20a467021cb")
}

func TestRejectedPotSidesParity(t *testing.T) {
	inputs := []string{
		`decorated_pot[pot_decorations=["archer_pottery_sherd","brick","brick","brick","paper"]]`,
		`decorated_pot[pot_decorations=["bad","stone","brick","diamond"]]`,
		`decorated_pot[pot_decorations=[1,2,3,4]]`,
		`stone[pot_decorations=["archer_pottery_sherd","brick","brick","brick","paper"]]`,
		`stone[pot_decorations=["bad","stone","brick","diamond"]]`,
		`stone[pot_decorations=[1,2,3,4]]`,
		`stone[pot_decorations=["brick","brick","brick","bad"]]`,
		`decorated_pot[pot_decorations="brick"]`,
		`stone[pot_decorations=["minecraft:"]]`,
		`stone[pot_decorations=["demo:brick"]]`,
		`stone[pot_decorations=["Brick"]]`,
		`stone[pot_decorations=[I;1,2,3,4]]`,
		`stone[pot_decorations=[{}]]`,
	}
	runRejectedStorageCommands(t, "BadSides", inputs, "d94d07141199e01d4bb6abe3b90f7ba8458b3afeb12d1a906f8cdcf7e63c8cf8")
}

func TestCreativePotSidesParity(t *testing.T) {
	runEntityReach(t, "PotEdit", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		for _, name := range []string{"decorated_pot", "stone"} {
			// Nil removes the component. An empty addition still has a count byte.
			for _, sides := range [][]string{{}, {"archer_pottery_sherd"}, {"archer_pottery_sherd", "brick"}, {"archer_pottery_sherd", "brick", "brick"}, {"brick", "brick", "brick", "brick"}, {"archer_pottery_sherd", "brick", "brick", "brick"}, {"air", "brick", "brick", "brick"}, nil} {
				m.command("clear @s")
				var packet protocol.Buffer
				packet.Short(36)
				packet.VarInt(1)
				packet.VarInt(world.ItemIDs[name])
				if sides == nil {
					packet.VarInt(0)
					packet.VarInt(1)
					packet.VarInt(74)
				} else {
					packet.VarInt(1)
					packet.VarInt(0)
					packet.VarInt(74)
					var body protocol.Buffer
					body.VarInt(int32(len(sides)))
					for _, side := range sides {
						body.VarInt(world.ItemIDs[side])
					}
					packet.VarInt(int32(len(body.Bytes())))
					packet.Raw(body.Bytes())
				}
				watch := func(q conformance.Packet) {
					switch q.ID {
					case server.IDPlaySetHeldItemCB, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
						t.Fatalf("unexpected correction %s %v %x %x", name, sides, q.ID, q.Data)
					}
				}
				sendChatWirePacket(t, m.client, server.IDPlayCreativeSlotSB, packet.Bytes())
				waitInventoryFrames(m, watch)
				after := m.query(m.client.EntityID, watch)
				item := map[string]any{"Slot": int8(0), "count": int32(1), "id": "minecraft:" + name}
				switch {
				case sides == nil && name == "decorated_pot":
					item["components"] = map[string]any{"!minecraft:pot_decorations": map[string]any{}}
				case sides != nil && (name == "stone" || len(sides) > 0 && sides[0] != "brick"):
					full := []any{"minecraft:brick", "minecraft:brick", "minecraft:brick", "minecraft:brick"}
					for i, v := range sides {
						full[i] = "minecraft:" + v
					}
					item["components"] = map[string]any{"minecraft:pot_decorations": nbt.List{Elem: nbt.TagString, Items: full}}
				}
				want := nbt.List{Elem: nbt.TagCompound, Items: []any{item}}
				if after["SelectedItemSlot"] != int32(0) || !reflect.DeepEqual(after["Inventory"], want) {
					t.Fatalf("%s %v got %v want %v", name, sides, after["Inventory"], want)
				}
			}
		}
	})
}

func TestCraftPlainPotParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("PlainPotV", "PlainPotG")}, nil)
	defer tg.cleanup()
	gives := [][2]string{{"hotbar.0", "minecraft:brick"}, {"hotbar.1", "minecraft:brick"}, {"hotbar.2", "minecraft:brick"}, {"hotbar.3", "minecraft:brick"}}
	for _, target := range []struct{ name, addr string }{{"PlainPotV", tg.vanilla}, {"PlainPotG", tg.mcgo}} {
		d := newClickDriverOn(t, target.addr, target.name, "minecraft:crafting_table", 12, gives, nil)
		for i, slot := range []int16{2, 4, 6, 8} {
			d.click("brick", int16(37+i), 0, 0, false, false)
			d.click("side", slot, 0, 0, false, false)
		}
		result := d.snap.menu[0]
		d.click("take", 0, 0, 0, false, false)
		held := d.snap.carried
		d.click("park", 10, 0, 0, false, false)
		want := stackKey(server.ItemStack{ID: world.ItemIDs["decorated_pot"], Count: 1})
		if result != want || held != want || d.snap.menu[10] != want || d.snap.carried != "-" {
			t.Errorf("%s preview=%s carried=%s parked=%s cursor=%s want=%s", target.name, result, held, d.snap.menu[10], d.snap.carried, want)
		}
		for _, slot := range []int32{0, 2, 4, 6, 8} {
			if left := d.snap.menu[slot]; left != "-" {
				t.Errorf("%s leftover %d=%s", target.name, slot, left)
			}
		}
	}
}
