//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

var equipmentCasesBB = []struct{ input, wire, item, key, reason string }{
	{input: `stone[equippable={slot:"mainhand"}]`, wire: "010101002000470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "mainhand"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"offhand"}]`, wire: "010101002005470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "offhand"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"feet"}]`, wire: "010101002001470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "feet"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"legs"}]`, wire: "010101002002470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "legs"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"chest"}]`, wire: "010101002003470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "chest"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"head"}]`, wire: "010101002004470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "head"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"body"}]`, wire: "010101002006470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "body"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"saddle"}]`, wire: "010101002007470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
	{input: `saddle[!equippable]`, wire: "01e106000120", item: `{components: {"!minecraft:equippable": {}}, count: 1, id: "minecraft:saddle"}`},
	{input: `stone[!equippable]`, wire: "01010000", item: `{count: 1, id: "minecraft:stone"}`},
	{input: `saddle[equippable={slot:"saddle"}]`, wire: "01e10601002007470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "saddle"}}, count: 1, id: "minecraft:saddle"}`},
	{input: `saddle[equippable={slot:"saddle",allowed_entities:"#minecraft:can_equip_saddle",asset_id:"minecraft:saddle",can_be_sheared:1b,equip_on_interact:1b,equip_sound:"minecraft:entity.horse.saddle",shearing_sound:"minecraft:item.saddle.unequip"}]`, wire: "01e1060000", item: `{count: 1, id: "minecraft:saddle"}`},
	{input: `stone[equippable={slot:"saddle",allowed_entities:"#minecraft:can_equip_saddle"}]`, wire: "01010100200747000001001a6d696e6563726166743a63616e5f65717569705f736164646c650101010000a40b", item: `{components: {"minecraft:equippable": {allowed_entities: "#minecraft:can_equip_saddle", slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"saddle",allowed_entities:["horse","donkey"]}]`, wire: "010101002007470000010342240101010000a40b", item: `{components: {"minecraft:equippable": {allowed_entities: ["minecraft:horse", "minecraft:donkey"], slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"saddle",allowed_entities:"minecraft:camel"}]`, wire: "0101010020074700000102130101010000a40b", item: `{components: {"minecraft:equippable": {allowed_entities: "minecraft:camel", slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"saddle",allowed_entities:[]}]`, wire: "01010100200747000001010101010000a40b", item: `{components: {"minecraft:equippable": {allowed_entities: [], slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"saddle",equip_sound:"minecraft:entity.camel.dash",asset_id:"bay",camera_overlay:"shore",allowed_entities:["horse","trader_llama"],dispensable:0b,swappable:0b,damage_on_hurt:0b,equip_on_interact:1b,can_be_sheared:1b,shearing_sound:"minecraft:entity.horse.jump"}]`, wire: "0101010020078602010d6d696e6563726166743a626179010f6d696e6563726166743a73686f726501034287010000000101e106", item: `{components: {"minecraft:equippable": {dispensable: 0b, equip_on_interact: 1b, equip_sound: "minecraft:entity.camel.dash", allowed_entities: ["minecraft:horse", "minecraft:trader_llama"], camera_overlay: "minecraft:shore", shearing_sound: "minecraft:entity.horse.jump", slot: "saddle", asset_id: "minecraft:bay", swappable: 0b, damage_on_hurt: 0b, can_be_sheared: 1b}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"body",equip_sound:{sound_id:"dock:note"},shearing_sound:{sound_id:"dock:end",range:9.5f}}]`, wire: "0101010020060009646f636b3a6e6f74650000000001010100000008646f636b3a656e640141180000", item: `{components: {"minecraft:equippable": {equip_sound: {sound_id: "dock:note"}, shearing_sound: {sound_id: "dock:end", range: 9.5f}, slot: "body"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"head",equip_sound:"missing",swappable:0b}]`, key: "arguments.item.component.malformed", reason: `Failed to get element ResourceKey[minecraft:sound_event / minecraft:missing]`},
	{input: `stone[equippable={slot:"unknown"}]`, key: "arguments.item.component.malformed", reason: `Unknown element name:unknown`},
	{input: `stone[equippable={}]`, key: "arguments.item.component.malformed", reason: `No key slot in MapLike[{}]`},
	{input: `stone[equippable={slot:"head",allowed_entities:"#minecraft:zzz"}]`, key: "arguments.item.component.malformed", reason: `Missing tag: 'minecraft:zzz' in 'minecraft:entity_type'`},
	{input: `stone[equippable={slot:"head",allowed_entities:"minecraft:zzz"}]`, key: "arguments.item.component.malformed", reason: `Failed to parse either. First: Not a tag id; Second: Failed to parse either. First: Not a list: "minecraft:zzz"; Second: Failed to get element minecraft:zzz`},
	{input: `stone[equippable={slot:1b}]`, key: "arguments.item.component.malformed", reason: `Not a string`},
	{input: `stone[equippable={slot:"feet",can_be_sheared:2b}]`, wire: "010101002001470000000101010001a40b", item: `{components: {"minecraft:equippable": {slot: "feet", can_be_sheared: 1b}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"saddle",can_be_sheared:1,swappable:false}]`, wire: "010101002007470000000100010001a40b", item: `{components: {"minecraft:equippable": {slot: "saddle", swappable: 0b, can_be_sheared: 1b}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"saddle",swappable:"true"}]`, key: "arguments.item.component.malformed", reason: `Not a number`},
	{input: `stone[equippable={slot:"saddle",allowed_entities:["minecraft:horse","horse"]}]`, wire: "010101002007470000010342420101010000a40b", item: `{components: {"minecraft:equippable": {allowed_entities: ["minecraft:horse", "minecraft:horse"], slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"body",allowed_entities:["minecraft:horse"]}]`, wire: "0101010020064700000102420101010000a40b", item: `{components: {"minecraft:equippable": {allowed_entities: "minecraft:horse", slot: "body"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"body",allowed_entities:"#can_equip_saddle"}]`, wire: "01010100200647000001001a6d696e6563726166743a63616e5f65717569705f736164646c650101010000a40b", item: `{components: {"minecraft:equippable": {allowed_entities: "#minecraft:can_equip_saddle", slot: "body"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"saddle",asset_id:"Upper"}]`, key: "arguments.item.component.malformed", reason: `Not a valid resource location: Upper Non [a-z0-9/._-] character in path of location: minecraft:Upper`},
	{input: `stone[equippable={slot:"body",equip_sound:{}}]`, key: "arguments.item.component.malformed", reason: `No key sound_id in MapLike[{}]`},
	{input: `stone[equippable={slot:"head",equip_sound:{sound_id:"entity.horse.jump",range:-2f}}]`, wire: "010101002004001b6d696e6563726166743a656e746974792e686f7273652e6a756d7001c00000000000000101010000a40b", item: `{components: {"minecraft:equippable": {equip_sound: {sound_id: "minecraft:entity.horse.jump", range: -2.0f}, slot: "head"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"offhand",equip_sound:"item.armor.equip_generic",shearing_sound:"item.shears.snip"}]`, wire: "010101002005470000000101010000a40b", item: `{components: {"minecraft:equippable": {slot: "offhand"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"head",allowed_entities:["xyz"]}]`, key: "arguments.item.component.malformed", reason: `Failed to get element minecraft:xyz`},
	{input: `stone[equippable={slot:"body",camera_overlay:23}]`, key: "arguments.item.component.malformed", reason: `Not a string`},
	{input: `stone[equippable={slot:"head",allowed_entities:"#nope"}]`, key: "arguments.item.component.malformed", reason: `Missing tag: 'minecraft:nope' in 'minecraft:entity_type'`},
	{input: `stone[equippable={slot:"saddle",allowed_entities:"horse",unknown:23}]`, wire: "0101010020074700000102420101010000a40b", item: `{components: {"minecraft:equippable": {allowed_entities: "minecraft:horse", slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[equippable={slot:"saddle",equip_sound:{sound_id:"dock:bell",range:0}}]`, wire: "0101010020070009646f636b3a62656c6c01000000000000000101010000a40b", item: `{components: {"minecraft:equippable": {equip_sound: {sound_id: "dock:bell", range: 0.0f}, slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
	{input: `stone[!equippable,equippable={slot:"body"}]`, key: "arguments.item.component.repeated", reason: `minecraft:equippable`},
	{input: `stone[equippable={slot:"body"},!equippable]`, key: "arguments.item.component.repeated", reason: `minecraft:equippable`},
	{input: `stone[equippable=1]`, key: "arguments.item.component.malformed", reason: `Not a map: 1`},
	{input: `stone[equippable={slot:"saddle",allowed_entities:"#horse"}]`, key: "arguments.item.component.malformed", reason: `Missing tag: 'minecraft:horse' in 'minecraft:entity_type'`},
}

// Pair the exact slot patch with the selected item's native component
// data. Invalid replacements must leave both the revision and item alone.
func TestEquippableWireParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		p.extra = append(p.extra, server.IDPlayContainerSlot)
		var state int32 = -1
		var last string
		for i, tc := range equipmentCasesBB {
			var slots []string
			var key, reason, item string
			observe := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayContainerSlot:
					r := protocol.NewPacketReader(q.Data)
					menu, e1 := r.VarInt()
					next, e2 := r.VarInt()
					slot, e3 := r.Short()
					if e1 != nil || e2 != nil || e3 != nil || menu != 0 || slot != 36 || state >= 0 && next != state+1 {
						t.Fatalf("case %d previous state %d received %x", i, state, q.Data)
					}
					state = next
					data, _ := r.Read(r.Remaining())
					slots = append(slots, fmt.Sprintf("%x", data))
				case server.IDPlaySystemChatCB:
					k, a, ok := componentArgs(fmt.Sprintf("%#x:%s", q.ID, q.Data))
					if !ok {
						return
					}
					switch k {
					case "commands.item.entity.set.success.single":
						key = k
					case "arguments.item.component.malformed", "arguments.item.component.repeated":
						key = k
						if len(a) > 0 {
							reason = mobKBComponentTextBB(a[len(a)-1])
						}
					case "commands.data.entity.query":
						if len(a) > 0 {
							item = mobKBComponentTextBB(a[len(a)-1])
						}
					}
				}
			}
			p.observe = observe
			for _, q := range capturePlayCommand(t, p.peer, "item replace entity @s hotbar.0 with "+tc.input, p.extra...) {
				observe(q)
			}
			p.waitPlayerFrames("MenuTicks", 2)
			for _, q := range capturePlayCommand(t, p.peer, "data get entity @s SelectedItem", p.extra...) {
				observe(q)
			}
			if tc.key == "" {
				if len(slots) != 1 || slots[0] != tc.wire || key != "commands.item.entity.set.success.single" {
					t.Errorf("case %d %s got %s %s, slots %v, want %s", i, tc.input, key, reason, slots, tc.wire)
				}
				last = tc.item
			} else if len(slots) > 0 || key != tc.key || reason != tc.reason {
				t.Errorf("case %d %s got %s %q, slots %v, want %s %q", i, tc.input, key, reason, slots, tc.key, tc.reason)
			}
			if item != last {
				t.Errorf("case %d selected item %s, want %s", i, item, last)
			}
			if i == 16 {
				args := p.command(`data get entity @s SelectedItem.components."minecraft:equippable"`, "commands.data.entity.query")
				const full = `{dispensable: 0b, equip_on_interact: 1b, equip_sound: "minecraft:entity.camel.dash", allowed_entities: ["minecraft:horse", "minecraft:trader_llama"], camera_overlay: "minecraft:shore", shearing_sound: "minecraft:entity.horse.jump", slot: "saddle", asset_id: "minecraft:bay", swappable: 0b, damage_on_hurt: 0b, can_be_sheared: 1b}`
				if len(args) != 2 || mobKBComponentTextBB(args[1]) != full {
					t.Errorf("component order %v, want %s", args, full)
				}
			}
		}
	})
}
