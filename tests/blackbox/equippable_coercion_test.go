//go:build blackbox

package blackbox

import (
	"encoding/hex"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCreativeComponentValuesParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		t := p.t
		// Clear to a distinct sentinel after every write so that ignoring a
		// repeated or noncanonical representation cannot satisfy the next check.
		for _, tc := range []struct{ name, body, want string }{
			{"max_damage", "0101010002010c", `{components: {"minecraft:max_damage": 12}, count: 1, id: "minecraft:stone"}`},
			{"stack_1", "01010100010101", `{components: {"minecraft:max_stack_size": 1}, count: 1, id: "minecraft:stone"}`},
			{"damage_0", "01010100030100", `{components: {"minecraft:damage": 0}, count: 1, id: "minecraft:stone"}`},
			{"unbreakable", "010101000400", `{components: {"minecraft:unbreakable": {}}, count: 1, id: "minecraft:stone"}`},
			{"unbreakable_padded", "010101000402ffff", `{components: {"minecraft:unbreakable": {}}, count: 1, id: "minecraft:stone"}`},
			{"max_stack_removed", "0101010102011001", `{components: {"minecraft:max_damage": 16, "!minecraft:max_stack_size": {}}, count: 1, id: "minecraft:stone"}`},
			{"one_max", "01010200010101020114", `{components: {"minecraft:max_stack_size": 1, "minecraft:max_damage": 20}, count: 1, id: "minecraft:stone"}`},
			{"sword_stack", "01bf070100010102", `{components: {"minecraft:max_stack_size": 2}, count: 1, id: "minecraft:iron_sword"}`},
			{"no_damage", "01bf07000103", `{components: {"!minecraft:damage": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"no_size", "01bf07000101", `{components: {"!minecraft:max_stack_size": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"no_max", "01bf07000102", `{components: {"!minecraft:max_damage": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"excess", "01bf0701000302f403", `{components: {"minecraft:damage": 500}, count: 1, id: "minecraft:iron_sword"}`},
			{"stone_limited", "03010100010102", `{count: 1, id: "minecraft:stick"}`},
			{"stone_fits", "02010100010102", `{components: {"minecraft:max_stack_size": 2}, count: 2, id: "minecraft:stone"}`},
			{"stone_unlimited", "40010000", `{count: 64, id: "minecraft:stone"}`},
			{"stone_count65", "41010000", `{count: 1, id: "minecraft:stick"}`},
			{"stone99", "63010100010163", `{components: {"minecraft:max_stack_size": 99}, count: 99, id: "minecraft:stone"}`},
			{"sword_extra", "02bf070000", `{count: 1, id: "minecraft:stick"}`},
			{"sword_fits", "02bf07010101010202", `{components: {"minecraft:max_stack_size": 2, "!minecraft:max_damage": {}}, count: 2, id: "minecraft:iron_sword"}`},
			{"no_size2", "0201000101", `{count: 1, id: "minecraft:stick"}`},
			{"stone_missing", "0101000103", `{count: 1, id: "minecraft:stone"}`},
			{"over_zero", "01bf070100030100", `{count: 1, id: "minecraft:iron_sword"}`},
			{"neg_zeroed", "01bf0702000305ffffffff0f030100", `{count: 1, id: "minecraft:iron_sword"}`},
			{"neg_removed", "01bf0701010305ffffffff0f03", `{components: {"!minecraft:damage": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"no_max_add", "01bf07010102010902", `{components: {"!minecraft:max_damage": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"default_max", "01bf0701000202fa01", `{count: 1, id: "minecraft:iron_sword"}`},
			{"custom_sword", "01bf07040001010102010c0301070400", `{components: {"minecraft:damage": 7, "minecraft:unbreakable": {}, "minecraft:max_damage": 12}, count: 1, id: "minecraft:iron_sword"}`},
			{"same_damage", "01010200030109030101", `{components: {"minecraft:damage": 1}, count: 1, id: "minecraft:stone"}`},
			{"max_and_one", "01010200020106010101", `{components: {"minecraft:max_stack_size": 1, "minecraft:max_damage": 6}, count: 1, id: "minecraft:stone"}`},
			{"unbreakable_removed", "01bf070101040004", `{count: 1, id: "minecraft:iron_sword"}`},
			{"removed_all", "01bf07000401020304", `{components: {"!minecraft:max_damage": {}, "!minecraft:damage": {}, "!minecraft:max_stack_size": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"new_nondamage", "01bf070301010108030103040002", `{components: {"minecraft:max_stack_size": 8, "minecraft:damage": 3, "minecraft:unbreakable": {}, "!minecraft:max_damage": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"padded_max", "01bf070100020205ff", `{components: {"minecraft:max_damage": 5}, count: 1, id: "minecraft:iron_sword"}`},
			{"stack_99", "01010100010163", `{components: {"minecraft:max_stack_size": 99}, count: 1, id: "minecraft:stone"}`},
			{"double_sword", "02bf070100010102", `{components: {"minecraft:max_stack_size": 2}, count: 2, id: "minecraft:iron_sword"}`},
			{"unbreakable_double", "02bf0702000101020400", `{components: {"minecraft:max_stack_size": 2, "minecraft:unbreakable": {}}, count: 2, id: "minecraft:iron_sword"}`},
			{"both_double", "0201030001010202011303010c", `{components: {"minecraft:max_stack_size": 2, "minecraft:damage": 12, "minecraft:max_damage": 19}, count: 2, id: "minecraft:stone"}`},
			{"absent_damage_double", "02010200010102020113", `{components: {"minecraft:max_stack_size": 2, "minecraft:max_damage": 19}, count: 2, id: "minecraft:stone"}`},
			{"damaged_all", "40010200020102030101", `{components: {"minecraft:damage": 1, "minecraft:max_damage": 2}, count: 64, id: "minecraft:stone"}`},
			{"too_many", "41010200020102030101", `{count: 1, id: "minecraft:stick"}`},
			{"oversized_damage", "02bf0702000101020302fc01", `{components: {"minecraft:max_stack_size": 2, "minecraft:damage": 252}, count: 2, id: "minecraft:iron_sword"}`},
			{"removed_damage_double", "02bf07010101010203", `{components: {"minecraft:max_stack_size": 2, "!minecraft:damage": {}}, count: 2, id: "minecraft:iron_sword"}`},
			{"removed_only", "02bf07000102", `{count: 1, id: "minecraft:stick"}`},
			{"damaged_stack", "02010200030102010102", `{components: {"minecraft:max_stack_size": 2, "minecraft:damage": 2}, count: 2, id: "minecraft:stone"}`},
			{"size_twice", "02010200010101010102", `{components: {"minecraft:max_stack_size": 2}, count: 2, id: "minecraft:stone"}`},
			{"stack_invalid_ignored", "02010200010100010102", `{components: {"minecraft:max_stack_size": 2}, count: 2, id: "minecraft:stone"}`},
			{"size_remove", "0101010101010001", `{components: {"!minecraft:max_stack_size": {}}, count: 1, id: "minecraft:stone"}`},
			{"max_twice", "01bf070200020100020102", `{components: {"minecraft:max_damage": 2}, count: 1, id: "minecraft:iron_sword"}`},
			{"max_remove", "01bf07010102010002", `{components: {"!minecraft:max_damage": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"zero_removed", "0101010103010003", `{count: 1, id: "minecraft:stone"}`},
			{"order_duplicate", "010103000301000400030101", `{components: {"minecraft:damage": 1, "minecraft:unbreakable": {}}, count: 1, id: "minecraft:stone"}`},
			{"unbreakable_order", "010102000400030101", `{components: {"minecraft:unbreakable": {}, "minecraft:damage": 1}, count: 1, id: "minecraft:stone"}`},
			{"repair_order", "01bf07010113010103", `{components: {"minecraft:repair_cost": 1, "!minecraft:damage": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"weapon_no_cost", "010101001d050000000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 0}}, count: 1, id: "minecraft:stone"}`},
			{"weapon_base", "010101001d05013f800000", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 1.0f}}, count: 1, id: "minecraft:stone"}`},
			{"weapon_pad", "010101001d06023f80000000", `{components: {"minecraft:weapon": {item_damage_per_attack: 2, disable_blocking_for_seconds: 1.0f}}, count: 1, id: "minecraft:stone"}`},
			{"weapon_overridden", "010102001d09ffffffff0f000000001d05013f800000", `{components: {"minecraft:weapon": {disable_blocking_for_seconds: 1.0f}}, count: 1, id: "minecraft:stone"}`},
			{"weapon_removed", "010101011d0501bf8000001d", `{count: 1, id: "minecraft:stone"}`},
			{"weapon_axe", "01c20701001d050240a00000", `{count: 1, id: "minecraft:iron_axe"}`},
			{"weapon_sword", "01bf0700011d", `{components: {"!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"weapon_sword_both", "01bf0701011d05027f8000001d", `{components: {"!minecraft:weapon": {}}, count: 1, id: "minecraft:iron_sword"}`},
			{"weapon_stone_mixed", "010102001d05073e800000130102", `{components: {"minecraft:weapon": {item_damage_per_attack: 7, disable_blocking_for_seconds: 0.25f}, "minecraft:repair_cost": 2}, count: 1, id: "minecraft:stone"}`},
			{"glider", "01e30701002200", `{components: {"minecraft:glider": {}}, count: 1, id: "minecraft:iron_chestplate"}`},
			{"glider_padding", "010101002202dead", `{components: {"minecraft:glider": {}}, count: 1, id: "minecraft:stone"}`},
			{"glider_noop", "01fa0601002200", `{count: 1, id: "minecraft:elytra"}`},
			{"glider_missing", "01fa06000122", `{components: {"!minecraft:glider": {}}, count: 1, id: "minecraft:elytra"}`},
			{"glider_add_remove", "01010101220022", `{count: 1, id: "minecraft:stone"}`},
			{"glider_and_cost", "01e30702002200130103", `{components: {"minecraft:glider": {}, "minecraft:repair_cost": 3}, count: 1, id: "minecraft:iron_chestplate"}`},
			{"slot_eight", "01010100200c08470000000101010000a40b", `{components: {"minecraft:equippable": {slot: "mainhand"}}, count: 1, id: "minecraft:stone"}`},
			{"slot_minus_one", "010101002010ffffffff0f470000000101010000a40b", `{components: {"minecraft:equippable": {slot: "mainhand"}}, count: 1, id: "minecraft:stone"}`},
			{"extra", "01010100200d07470000000101010000a40b01", `{components: {"minecraft:equippable": {slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
			{"flag_two", "01010100200c07470000000201010000a40b", `{components: {"minecraft:equippable": {slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
			{"slot_nine", "01010100200c09470000000101010000a40b", `{components: {"minecraft:equippable": {slot: "mainhand"}}, count: 1, id: "minecraft:stone"}`},
			{"slot_127", "01010100200c7f470000000101010000a40b", `{components: {"minecraft:equippable": {slot: "mainhand"}}, count: 1, id: "minecraft:stone"}`},
			{"slot_130", "01010100200d8201470000000101010000a40b", `{components: {"minecraft:equippable": {slot: "mainhand"}}, count: 1, id: "minecraft:stone"}`},
			{"flag_high", "01010100200c0747000000010101ff80a40b", `{components: {"minecraft:equippable": {equip_on_interact: 1b, slot: "saddle", can_be_sheared: 1b}}, count: 1, id: "minecraft:stone"}`},
			{"present_two", "0101010020100747020362617900000101010000a40b", `{components: {"minecraft:equippable": {slot: "saddle", asset_id: "minecraft:bay"}}, count: 1, id: "minecraft:stone"}`},
			{"id_colon", "010101002011074701043a62617900000101010000a40b", `{components: {"minecraft:equippable": {slot: "saddle", asset_id: "minecraft:bay"}}, count: 1, id: "minecraft:stone"}`},
			{"direct_range", "01010100201b070009646f636b3a62656c6c02c00000000000000101010000a40b", `{components: {"minecraft:equippable": {equip_sound: {sound_id: "dock:bell", range: -2.0f}, slot: "saddle"}}, count: 1, id: "minecraft:stone"}`},
			{"one", "0101010013010b", `{components: {"minecraft:repair_cost": 11}, count: 1, id: "minecraft:stone"}`},
			{"padded_cost", "0101010013020bff", `{components: {"minecraft:repair_cost": 11}, count: 1, id: "minecraft:stone"}`},
			{"padded_equip_and_cost", "01010200200e07470000000101010000a40b80ff130107", `{components: {"minecraft:equippable": {slot: "saddle"}, "minecraft:repair_cost": 7}, count: 1, id: "minecraft:stone"}`},
			{"double_remove", "010100021313", `{components: {"!minecraft:repair_cost": {}}, count: 1, id: "minecraft:stone"}`},
			{"both_cost", "0101010113010b13", `{components: {"!minecraft:repair_cost": {}}, count: 1, id: "minecraft:stone"}`},
			{"cost_cleared_twice", "010101021301051313", `{components: {"!minecraft:repair_cost": {}}, count: 1, id: "minecraft:stone"}`},
			{"double_cost", "0101020013010b13010c", `{components: {"minecraft:repair_cost": 12}, count: 1, id: "minecraft:stone"}`},
			{"double_equip", "01010200200c07470000000101010000a40b200c01470000000101010000a40b", `{components: {"minecraft:equippable": {slot: "feet"}}, count: 1, id: "minecraft:stone"}`},
			{"triple_cost", "01010300130102130101130100", `{count: 1, id: "minecraft:stone"}`},
			{"double_charge_obsolete", "010102001305ffffffff0f130102", `{components: {"minecraft:repair_cost": 2}, count: 1, id: "minecraft:stone"}`},
			{"equipped_then_removed", "01010101200c07470000000101010000a40b20", `{count: 1, id: "minecraft:stone"}`},
			{"single_expensive", "010101001305ffffffff07", `{components: {"minecraft:repair_cost": 2147483647}, count: 1, id: "minecraft:stone"}`},
			{"twice_removed_equippable", "010100022020", `{count: 1, id: "minecraft:stone"}`},
			{"equip_cost_equip", "01010300200c07470000000101010000a40b130102200c01470000000101010000a40b", `{components: {"minecraft:equippable": {slot: "feet"}, "minecraft:repair_cost": 2}, count: 1, id: "minecraft:stone"}`},
		} {
			data, err := hex.DecodeString(tc.body)
			if err != nil {
				t.Fatal(err)
			}
			var b protocol.Buffer
			b.Short(36)
			b.Raw(data)
			sendChatWirePacket(t, p.peer, server.IDPlayCreativeSlotSB, b.Bytes())
			p.waitPlayerFrames("MenuTicks", 2)
			args := p.command("data get entity @s SelectedItem", "commands.data.entity.query")
			if len(args) != 2 || mobKBComponentTextBB(args[1]) != tc.want {
				t.Fatalf("%s: item %v, want %s", tc.name, args, tc.want)
			}
			p.command("item replace entity @s hotbar.0 with stick", "commands.item.entity.set.success.single")
		}
	})
}
