//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Check slot acceptance separately from attribute protection and wear.
// An item may protect the player without losing durability or wear
// without providing any armor.
func TestEquippableWearParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const put = "item replace entity @s armor.chest with "
		const success = "commands.item.entity.set.success.single"
		const health = "data get entity @s Health"
		const chest = "data get entity @s equipment.chest"
		d.command("gamemode survival", "commands.gamemode.success.self")
		d.command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
		d.command("scoreboard objectives add hitTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock("hitTime")
		var revision int32
		var events []string
		d.extra = []int32{server.IDPlayContainerSlot, server.IDPlayEntityEvent, server.IDPlaySetPlayerInventory}
		d.observe = func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayContainerSlot:
				r := protocol.NewPacketReader(p.Data)
				m, a := r.VarInt()
				state, b := r.VarInt()
				idx, c := r.Short()
				if a != nil || b != nil || c != nil || m != 0 || idx != 6 || state <= 0 || revision != 0 && state != revision+1 {
					t.Fatalf("slot %x after %d", p.Data, revision)
				}
				revision = state
				events = append(events, fmt.Sprintf("slot %x", p.Data[len(p.Data)-r.Remaining():]))
			case server.IDPlaySetPlayerInventory, server.IDPlayEntityEvent:
				events = append(events, fmt.Sprintf("%x %x", p.ID, p.Data))
			}
		}
		query := func(want string) {
			t.Helper()
			if want == "" {
				relReplies(t, d, chest, "arguments.nbtpath.nothing_found")
			} else {
				relData(t, d, chest, want)
			}
		}
		for _, tc := range []struct{ item, before, after, hp, slot string }{
			{`iron_chestplate`, `{count: 1, id: "minecraft:iron_chestplate"}`, `{components: {"minecraft:damage": 2}, count: 1, id: "minecraft:iron_chestplate"}`, "12.639999f", "01e30701000302"},
			{`iron_chestplate[!equippable]`, ``, ``, "12.0f", ""},
			{`iron_chestplate[!damage]`, `{components: {"!minecraft:damage": {}}, count: 1, id: "minecraft:iron_chestplate"}`, `{components: {"!minecraft:damage": {}}, count: 1, id: "minecraft:iron_chestplate"}`, "12.639999f", ""},
			{`iron_chestplate[!max_damage]`, `{components: {"!minecraft:max_damage": {}}, count: 1, id: "minecraft:iron_chestplate"}`, `{components: {"!minecraft:max_damage": {}}, count: 1, id: "minecraft:iron_chestplate"}`, "12.639999f", ""},
			{`iron_chestplate[unbreakable={}]`, `{components: {"minecraft:unbreakable": {}}, count: 1, id: "minecraft:iron_chestplate"}`, `{components: {"minecraft:unbreakable": {}}, count: 1, id: "minecraft:iron_chestplate"}`, "12.639999f", ""},
			{`iron_chestplate[max_damage=2]`, `{components: {"minecraft:max_damage": 2}, count: 1, id: "minecraft:iron_chestplate"}`, ``, "12.639999f", "00"},
			{`iron_chestplate[damage=238,max_damage=239]`, `{components: {"minecraft:damage": 238, "minecraft:max_damage": 239}, count: 1, id: "minecraft:iron_chestplate"}`, ``, "12.639999f", "00"},
			{`iron_chestplate[equippable={slot:'head'}]`, ``, ``, "12.0f", ""},
			{`iron_chestplate[equippable={slot:'chest',damage_on_hurt:false}]`, `{components: {"minecraft:equippable": {slot: "chest", damage_on_hurt: 0b}}, count: 1, id: "minecraft:iron_chestplate"}`, `{components: {"minecraft:equippable": {slot: "chest", damage_on_hurt: 0b}}, count: 1, id: "minecraft:iron_chestplate"}`, "12.639999f", ""},
			{`iron_chestplate[equippable={slot:'chest',allowed_entities:'minecraft:cow'}]`, `{components: {"minecraft:equippable": {allowed_entities: "minecraft:cow", slot: "chest"}}, count: 1, id: "minecraft:iron_chestplate"}`, `{components: {"minecraft:equippable": {allowed_entities: "minecraft:cow", slot: "chest"}, "minecraft:damage": 2}, count: 1, id: "minecraft:iron_chestplate"}`, "12.639999f", "01e3070200200347000001021e0101010000a40b0302"},
			{`iron_sword`, ``, ``, "12.0f", ""},
			{`iron_sword[equippable={slot:'chest'}]`, `{components: {"minecraft:equippable": {slot: "chest"}}, count: 1, id: "minecraft:iron_sword"}`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:damage": 2}, count: 1, id: "minecraft:iron_sword"}`, "12.0f", "01bf0702002003470000000101010000a40b0302"},
			{`iron_sword[equippable={slot:'head'}]`, ``, ``, "12.0f", ""},
			{`iron_sword[equippable={slot:'mainhand'}]`, ``, ``, "12.0f", ""},
			{`iron_sword[equippable={slot:'chest',damage_on_hurt:false}]`, `{components: {"minecraft:equippable": {slot: "chest", damage_on_hurt: 0b}}, count: 1, id: "minecraft:iron_sword"}`, `{components: {"minecraft:equippable": {slot: "chest", damage_on_hurt: 0b}}, count: 1, id: "minecraft:iron_sword"}`, "12.0f", ""},
			{`iron_sword[equippable={slot:'chest'},damage=249]`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:damage": 249}, count: 1, id: "minecraft:iron_sword"}`, ``, "12.0f", "00"},
			{`iron_sword[equippable={slot:'chest'},max_damage=2]`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:max_damage": 2}, count: 1, id: "minecraft:iron_sword"}`, ``, "12.0f", "00"},
			{`stick[equippable={slot:'chest'},max_stack_size=1,max_damage=10,damage=0]`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:max_stack_size": 1, "minecraft:damage": 0, "minecraft:max_damage": 10}, count: 1, id: "minecraft:stick"}`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:max_stack_size": 1, "minecraft:damage": 2, "minecraft:max_damage": 10}, count: 1, id: "minecraft:stick"}`, "12.0f", "01ce0704002003470000000101010000a40b0101020a0302"},
			{`stick[equippable={slot:'chest'},max_stack_size=1,max_damage=10]`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:max_stack_size": 1, "minecraft:max_damage": 10}, count: 1, id: "minecraft:stick"}`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:max_stack_size": 1, "minecraft:max_damage": 10}, count: 1, id: "minecraft:stick"}`, "12.0f", ""},
			{`stick[equippable={slot:'chest'},max_stack_size=1,max_damage=10,damage=0,unbreakable={}]`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:max_stack_size": 1, "minecraft:damage": 0, "minecraft:unbreakable": {}, "minecraft:max_damage": 10}, count: 1, id: "minecraft:stick"}`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:max_stack_size": 1, "minecraft:damage": 0, "minecraft:unbreakable": {}, "minecraft:max_damage": 10}, count: 1, id: "minecraft:stick"}`, "12.0f", ""},
			{`stick[equippable={slot:'chest'},max_stack_size=1,max_damage=1,damage=0]`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:max_stack_size": 1, "minecraft:damage": 0, "minecraft:max_damage": 1}, count: 1, id: "minecraft:stick"}`, ``, "12.0f", "00"},
			{`elytra`, `{count: 1, id: "minecraft:elytra"}`, `{count: 1, id: "minecraft:elytra"}`, "12.0f", ""},
			{`elytra[equippable={slot:'chest'}]`, `{components: {"minecraft:equippable": {slot: "chest"}}, count: 1, id: "minecraft:elytra"}`, `{components: {"minecraft:equippable": {slot: "chest"}, "minecraft:damage": 2}, count: 1, id: "minecraft:elytra"}`, "12.0f", "01fa0602002003470000000101010000a40b0302"},
			{`elytra[equippable={slot:'chest',damage_on_hurt:false}]`, `{components: {"minecraft:equippable": {slot: "chest", damage_on_hurt: 0b}}, count: 1, id: "minecraft:elytra"}`, `{components: {"minecraft:equippable": {slot: "chest", damage_on_hurt: 0b}}, count: 1, id: "minecraft:elytra"}`, "12.0f", ""},
			{`leather_boots`, ``, ``, "12.0f", ""},
			{`iron_helmet`, ``, ``, "12.0f", ""},
			{`wolf_armor`, ``, ``, "12.0f", ""},
			{`saddle[max_damage=5,damage=0]`, ``, ``, "12.0f", ""},
			{`carved_pumpkin[max_damage=10,max_stack_size=1,damage=0]`, ``, ``, "12.0f", ""},
		} {
			events = nil
			d.command("effect give @s instant_health 1 6 true", "commands.effect.give.success.single")
			key := success
			if tc.before == "" {
				key = "commands.item.target.no_changed.known_item"
			}
			d.command(put+tc.item, key)
			d.waitPlayerFrames("hitTime", 12)
			relData(t, d, health, "20.0f")
			query(tc.before)
			if tc.before == "" && len(events) != 0 || tc.before != "" && len(events) != 1 {
				t.Fatalf("%s install %v", tc.item, events)
			}
			events = nil
			d.command("damage @s 8 minecraft:mob_attack", "commands.damage.success")
			d.waitPlayerFrames("hitTime", 3)
			query(tc.after)
			relData(t, d, health, tc.hp)
			var want []string
			if tc.slot == "00" {
				want = append(want, fmt.Sprintf("%x %08x32", server.IDPlayEntityEvent, d.peer.EntityID))
			}
			if tc.slot != "" {
				want = append(want, "slot "+tc.slot)
			}
			if !slices.Equal(events, want) {
				t.Fatalf("%s events %v want %v", tc.item, events, want)
			}
			d.command(put+"air", success)
			d.waitPlayerFrames("hitTime", 2)
		}
	})
}

// The same head slot may wear in both phases. Only the final stack
// reaches the menu and every changed slot advances its revision once.
func TestArmorSlotOrderParity(t *testing.T) {
	var reference []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		d.command("gamemode survival", "commands.gamemode.success.self")
		d.command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
		d.command("scoreboard objectives add armorTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock("armorTime")
		d.extra = []int32{server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory}
		var current []any
		for j, tc := range []struct {
			head, chest, legs, feet int
			damage                  float64
			kind, hp                string
			allBroken               bool
			events                  string
		}{
			{0, 0, 0, 0, 8, "falling_anvil", "14.96f", false, "slot.0006000501d60701000303 slot.0007000601d70701000301 slot.0008000701d80701000301 slot.0009000801d90701000301"},
			{0, 0, 0, 0, 12, "falling_block", "11.900001f", false, "slot.000e000501d60701000305 slot.000f000601d70701000302 slot.0010000701d80701000302 slot.0011000801d90701000302"},
			{0, 0, 0, 0, 8, "falling_stalactite", "14.96f", false, "slot.0016000501d60701000303 slot.0017000601d70701000301 slot.0018000701d80701000301 slot.0019000801d90701000301"},
			{0, 0, 0, 0, 8, "mob_attack", "12.96f", false, "slot.001e000501d60701000302 slot.001f000601d70701000302 slot.0020000701d80701000302 slot.0021000801d90701000302"},
			{53, 79, 74, 64, 8, "falling_anvil", "14.96f", true, "break.31 break.34 break.33 break.32 slot.0026000500 slot.0027000600 slot.0028000700 slot.0029000800"},
			{52, 79, 74, 64, 8, "falling_block", "14.96f", true, "break.34 break.33 break.32 break.31 slot.002e000500 slot.002f000600 slot.0030000700 slot.0031000800"},
			{54, 0, 0, 0, 8, "falling_stalactite", "14.96f", false, "break.31 slot.0036000500 slot.0037000601d70701000301 slot.0038000701d80701000301 slot.0039000801d90701000301"},
			{54, 79, 74, 64, 8, "mob_attack", "12.96f", true, "break.34 break.33 break.32 break.31 slot.003e000500 slot.003f000600 slot.0040000700 slot.0041000800"},
			{52, 0, 74, 0, 8, "falling_anvil", "14.96f", false, "break.33 break.31 slot.0046000500 slot.0047000601d70701000301 slot.0048000700 slot.0049000801d90701000301"},
			{0, 79, 0, 64, 8, "falling_block", "14.96f", false, "break.34 break.32 slot.004e000501d60701000303 slot.004f000600 slot.0050000701d80701000301 slot.0051000800"},
			{0, 0, 0, 0, 16, "falling_anvil", "8.672f", false, "slot.0056000501d60701000307 slot.0057000601d70701000303 slot.0058000701d80701000303 slot.0059000801d90701000303"},
			{0, 0, 0, 0, 0.5, "falling_anvil", "19.727188f", false, "slot.005e000501d60701000302 slot.005f000601d70701000301 slot.0060000701d80701000301 slot.0061000801d90701000301"},
			{0, 0, 0, 0, 1, "out_of_world", "19.0f", false, ""},
		} {
			d.observe = nil
			d.command("effect give @s instant_health 1 6 true", "commands.effect.give.success.single")
			for i, v := range []string{"head", "chest", "legs", "feet"} {
				gear := []string{"helmet", "chestplate", "leggings", "boots"}[i]
				n := []int{tc.head, tc.chest, tc.legs, tc.feet}[i]
				d.command(fmt.Sprintf("item replace entity @s armor.%s with leather_%s[damage=%d]", v, gear, n), "commands.item.entity.set.success.single")
			}
			d.waitPlayerFrames("armorTime", 12)
			equipment := func(missing bool) {
				t.Helper()
				cmd := "data get entity @s equipment"
				key := "commands.data.entity.query"
				if missing {
					key = "arguments.nbtpath.nothing_found"
				}
				args := relReplies(t, d, cmd, key)[0]
				if len(args) == 0 {
					t.Fatalf("case %d missing equipment reply", j)
				}
				data := args[len(args)-1]
				if reference != nil && !reflect.DeepEqual(reference[len(current)], data) {
					t.Errorf("case %d equipment %v want %v", j, data, reference[len(current)])
				}
				current = append(current, data)
			}
			equipment(false)
			var events []string
			d.observe = func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayEntityEvent:
					r := protocol.NewPacketReader(p.Data)
					id, a := r.Int()
					status, b := r.Byte()
					if a != nil || b != nil || r.Remaining() != 0 || id != d.peer.EntityID {
						t.Fatalf("%d event %x", j, p.Data)
					}
					events = append(events, fmt.Sprintf("break.%02x", status))
				case server.IDPlayContainerSlot:
					events = append(events, fmt.Sprintf("slot.%x", p.Data))
				case server.IDPlaySetPlayerInventory:
					t.Fatalf("case %d inventory %x", j, p.Data)
				}
			}
			d.command(fmt.Sprintf("damage @s %g minecraft:%s", tc.damage, tc.kind), "commands.damage.success")
			d.waitPlayerFrames("armorTime", 3)
			equipment(tc.allBroken)
			relData(t, d, "data get entity @s Health", tc.hp)
			if got := strings.Join(events, " "); got != tc.events {
				t.Errorf("case %d %s got %s want %s", j, tc.kind, got, tc.events)
			}
		}
		if reference == nil {
			reference = current
		}
	})
}
