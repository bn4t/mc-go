//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type predictedComponent struct {
	kind, checksum int32
}

// Send a pickup or placement in slot 36. Only the destination is occupied.
func (v playerCraftMover) predictTransfer(id int32, pickup bool, patch []predictedComponent, removed ...int32) {
	var b protocol.Buffer
	b.VarInt(0)
	b.VarInt(v.state)
	b.Short(36)
	b.Byte(0)
	b.VarInt(0)
	b.VarInt(1)
	b.Short(36)
	write := func(present bool) {
		b.Bool(present)
		if !present {
			return
		}
		b.VarInt(id)
		b.VarInt(1)
		b.VarInt(int32(len(patch)))
		for _, c := range patch {
			b.VarInt(c.kind)
			b.Int(c.checksum)
		}
		b.VarInt(int32(len(removed)))
		for _, typ := range removed {
			b.VarInt(typ)
		}
	}
	write(!pickup)
	write(pickup)
	sendChatWirePacket(v.t, v.peer, server.IDPlayClickContainerSB, b.Bytes())
}

func TestPlayerComponentPredictionWireParity(t *testing.T) {
	runEntityReach(t, "PatchPredict", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type patch = []predictedComponent
		// Values from the official 26.2 HashOps.CRC32C_INSTANCE.
		for _, tc := range []struct {
			item, args string
			fields     patch
		}{
			{"iron_pickaxe", "damage=153", patch{{3, 282119416}}},
			{"iron_sword", "repair_cost=7", patch{{19, -1726626450}}},
			{"quartz", `custom_name='Pick'`, patch{{6, -1797795331}}},
			{"diamond", `custom_name='Éclat🌘'`, patch{{6, -102712561}}},
			{"diamond_pickaxe", `damage=300,custom_name='Pick',repair_cost=7`, patch{{19, -1726626450}, {3, 2132257092}, {6, -1797795331}}},
			{"carved_pumpkin", "enchantments={binding_curse:1}", patch{{13, 596825990}}},
			{"enchanted_book", "stored_enchantments={mending:1}", patch{{42, 1034937864}}},
			{"diamond_sword", "enchantments={sharpness:5,unbreaking:3}", patch{{13, 1231404551}}},
			{"filled_map", "map_id=42", patch{{46, 504572232}}},
			{"ominous_bottle", "ominous_bottle_amplifier=3", patch{{63, -499649379}}},
			{"potion", "potion_duration_scale=0.75f", patch{{52, 1641025901}}},
			{"quartz", "custom_name=''", patch{{6, 1615905556}}},
			{"egg", "use_cooldown={seconds:0.001f}", patch{{26, -1923388253}}},
			{"snowball", "use_cooldown={seconds:0.4f,cooldown_group:'suite:test'}", patch{{26, 496422780}}},
			{"wind_charge", "use_cooldown={seconds:0.5f,cooldown_group:'wind_charge'}", patch{{26, -576510849}}},
			{"goat_horn", "instrument=sing_goat_horn", patch{{61, -1298604852}}},
			{"player_head", "note_block_sound=sing_goat_horn", patch{{71, -1298604852}}},
			{"leather_helmet", "dyed_color=123456789", patch{{44, 1030852774}}},
			{"quartz", "dye=red", patch{{43, -1939582294}}},
			{"salmon_bucket", "salmon/size=small", patch{{87, -159711913}}},
			{"axolotl_bucket", "axolotl/variant=lucy", patch{{105, 1962468702}}},
			{"tropical_fish_bucket", "tropical_fish/pattern=kob,tropical_fish/base_color=red,tropical_fish/pattern_color=blue", patch{{91, 199633461}, {89, -474873657}, {90, -1939582294}}},
		} {
			v.put("hotbar.0 with " + tc.item + "[" + tc.args + "]")
			v.checkComponentTransfer(tc.item, tc.fields)
		}
	})
}

func TestPlayerComponentCorrectionWireParity(t *testing.T) {
	runEntityReach(t, "PatchCorrect", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type patch = []predictedComponent
		v.put("hotbar.0 with diamond_pickaxe[damage=300,custom_name='Pick',repair_cost=7]")
		want := server.ItemStack{ID: world.ItemIDs["diamond_pickaxe"], Count: 1, Damage: 300, Name: "Pick", RepairCost: 7}
		for _, tc := range []struct {
			label   string
			fields  patch
			removed []int32
		}{
			{"omitted", nil, nil},
			{"subset", patch{{3, 2132257092}, {19, -1726626450}}, nil},
			{"wrong damage", patch{{6, -1797795331}, {3, 282119416}, {19, -1726626450}}, nil},
			{"wrong name", patch{{3, 2132257092}, {6, -102712561}, {19, -1726626450}}, nil},
			{"wrong repair cost", patch{{3, 2132257092}, {6, -1797795331}, {19, 1565579036}}, nil},
			{"extra", patch{{3, 2132257092}, {6, -1797795331}, {19, -1726626450}, {13, 596825990}}, nil},
			{"removal", patch{{3, 2132257092}, {6, -1797795331}, {19, -1726626450}}, []int32{13}},
		} {
			for _, pickup := range []bool{true, false} {
				v.predictTransfer(want.ID, pickup, tc.fields, tc.removed...)
				seen := false
				m.query(m.client.EntityID, func(p conformance.Packet) {
					switch p.ID {
					case server.IDPlayContainerSlot, server.IDPlaySetCarriedItem, server.IDPlayContainerContent, server.IDPlaySetPlayerInventory:
					default:
						return
					}
					r := protocol.NewPacketReader(p.Data)
					if seen || (pickup && p.ID != server.IDPlaySetCarriedItem) || (!pickup && p.ID != server.IDPlayContainerSlot) {
						m.t.Fatalf("%s pickup=%t unexpected packet %#x %x", tc.label, pickup, p.ID, p.Data)
					}
					if !pickup {
						v.state++
						win, a := r.VarInt()
						state, b := r.VarInt()
						slot, c := r.Short()
						if a != nil || b != nil || c != nil || win != 0 || state != v.state || slot != 36 {
							m.t.Fatalf("%s bad slot header %x", tc.label, p.Data)
						}
					}
					if it, err := readSlotBB(r); err != nil || it != want || r.Remaining() != 0 {
						m.t.Fatalf("%s bad correction %x: %v", tc.label, p.Data, err)
					}
					seen = true
				})
				if !seen {
					m.t.Fatalf("%s pickup=%t missing correction", tc.label, pickup)
				}
			}
		}
		v.stalePlayerPickup(m.t, 9, server.ItemStack{}, map[int32]server.ItemStack{36: want})
	})
}

func TestPlayerRemovedComponentWireParity(t *testing.T) {
	runEntityReach(t, "PatchRemove", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		for _, tc := range []struct {
			item, args string
			fields     []predictedComponent
			removed    []int32
		}{
			{"elytra", "!glider", nil, []int32{34}},
			{"iron_chestplate", "glider={},!repair_cost", []predictedComponent{{34, -982207288}}, []int32{19}},
			{"stone", "!repair_cost", nil, []int32{19}},
			{"saddle", "!repair_cost,!equippable", nil, []int32{32, 19}},
			{"iron_sword", "damage=153,!repair_cost", []predictedComponent{{3, 282119416}}, []int32{19}},
			{"goat_horn", "!instrument", nil, []int32{61}},
			{"ender_pearl", "!use_cooldown", nil, []int32{26}},
			{"wind_charge", "custom_name='Pick',!use_cooldown", []predictedComponent{{6, -1797795331}}, []int32{26}},
			{"wooden_spear", "!swing_animation", nil, []int32{40}},
			{"iron_spear", "damage=153,!swing_animation", []predictedComponent{{3, 282119416}}, []int32{40}},
			{"goat_horn", "custom_name='Pick',!instrument,!swing_animation", []predictedComponent{{6, -1797795331}}, []int32{40, 61}},
		} {
			v.put("hotbar.0 with " + tc.item + "[" + tc.args + "]")
			v.checkComponentTransfer(tc.item, tc.fields, tc.removed...)
		}
	})
}

func (v playerCraftMover) checkComponentTransfer(item string, fields []predictedComponent, removed ...int32) {
	v.t.Helper()
	for _, pickup := range []bool{true, false} {
		v.predictTransfer(world.ItemIDs[item], pickup, fields, removed...)
		player := v.query(v.client.EntityID, func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayContainerSlot, server.IDPlaySetCarriedItem, server.IDPlayContainerContent, server.IDPlaySetPlayerInventory:
				v.t.Fatalf("%s pickup=%t unexpected packet %#x %x", item, pickup, p.ID, p.Data)
			}
		})
		if pickup {
			if raw := player["Inventory"]; raw != nil {
				if list, ok := raw.(nbt.List); !ok || len(list.Items) != 0 {
					v.t.Fatalf("pickup left inventory %v", raw)
				}
			}
		} else if got := readCreativeDropInventory(v.t, player); len(got) != 1 || got[0] != (noteUseStack{Item: "minecraft:" + item, Count: 1}) {
			v.t.Fatalf("placement of %s left %v", item, got)
		}
	}
}
