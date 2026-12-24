//go:build blackbox

package blackbox

import "testing"

// Seeded offer bytes, typed components, costs and the next draw were
// measured independently on the unmodified server.
func TestMerchantBookDrawsParity(t *testing.T) {
	checkSeededMarkets(t, "BookMarket", []seededMarket{
		{"librarian", "plains", 1, 26, 923015, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07080001fa0901002a01180101a2080100", "emerald", 8, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:multishot": int32(1)}),
			stockOffer("9f07090001d902000000", "emerald", 9, "bookshelf", 1, 12, 1, 0.05),
		}},
		{"librarian", "plains", 2, 26, 923015, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07080001fa0901002a01180101a2080100", "emerald", 8, "enchanted_book", 1, 12, 5, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:multishot": int32(1)}),
			stockOffer("9f07010001f20a000000", "emerald", 1, "lantern", 1, 12, 5, 0.05),
		}},
		{"librarian", "plains", 3, 26, 923015, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07080001fa0901002a01180101a2080100", "emerald", 8, "enchanted_book", 1, 12, 10, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:multishot": int32(1)}),
			stockOffer("9f07010004de01000000", "emerald", 1, "glass", 4, 12, 10, 0.05),
		}},
		{"librarian", "plains", 4, 26, 923015, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07080001fa0901002a01180101a2080100", "emerald", 8, "enchanted_book", 1, 12, 15, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:multishot": int32(1)}),
			stockOffer("9f07050001bb08000000", "emerald", 5, "clock", 1, 12, 15, 0.05),
		}},
		{"librarian", "plains", 1, 1, 530721, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f070f0001fa0901002a01270101a2080100", "emerald", 15, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:thorns": int32(1)}),
			stockOffer("a1081800019f07000000", "paper", 24, "emerald", 1, 16, 2, 0.05),
		}},
		{"librarian", "plains", 1, 2, 674610, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07110001fa0901002a011f0101a2080100", "emerald", 17, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:respiration": int32(1)}),
			stockOffer("a1081800019f07000000", "paper", 24, "emerald", 1, 16, 2, 0.05),
		}},
		{"librarian", "plains", 1, 3, 337644, []merchantExample{
			stockOffer("9f07090001d902000000", "emerald", 9, "bookshelf", 1, 12, 1, 0.05),
			stockPatch(stockSecond(stockOffer("9f071c0001fa0901002a010a0201a2080100", "emerald", 28, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:fire_aspect": int32(2)}),
		}},
		{"librarian", "plains", 1, 4, 802110, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07050001fa0901002a01120101a2080100", "emerald", 5, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:looting": int32(1)}),
			stockOffer("a1081800019f07000000", "paper", 24, "emerald", 1, 16, 2, 0.05),
		}},
		{"librarian", "plains", 1, 5, 445071, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f070e0001fa0901002a01060201a2080100", "emerald", 14, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:density": int32(2)}),
			stockOffer("a1081800019f07000000", "paper", 24, "emerald", 1, 16, 2, 0.05),
		}},
		{"librarian", "plains", 1, 33, 666469, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f071e0001fa0901002a01170101a2080100", "emerald", 30, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:mending": int32(1)}),
			stockOffer("9f07090001d902000000", "emerald", 9, "bookshelf", 1, 12, 1, 0.05),
		}},
		{"librarian", "plains", 1, 56, 653352, []merchantExample{
			stockOffer("9f07090001d902000000", "emerald", 9, "bookshelf", 1, 12, 1, 0.05),
			stockPatch(stockSecond(stockOffer("9f070a0001fa0901002a01020101a2080100", "emerald", 10, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:binding_curse": int32(1)}),
		}},
		{"librarian", "plains", 1, 61, 388507, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f071e0001fa0901002a010e0101a2080100", "emerald", 30, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:frost_walker": int32(1)}),
			stockOffer("9f07090001d902000000", "emerald", 9, "bookshelf", 1, 12, 1, 0.05),
		}},
		{"librarian", "plains", 1, 75, 472820, []merchantExample{
			stockOffer("9f07090001d902000000", "emerald", 9, "bookshelf", 1, 12, 1, 0.05),
			stockPatch(stockSecond(stockOffer("9f071e0001fa0901002a01290101a2080100", "emerald", 30, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:vanishing_curse": int32(1)}),
		}},
		{"librarian", "plains", 1, 358, 250198, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07400001fa0901002a010e0201a2080100", "emerald", 64, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:frost_walker": int32(2)}),
			stockOffer("a1081800019f07000000", "paper", 24, "emerald", 1, 16, 2, 0.05),
		}},
		{"librarian", "plains", 1, 484, 664658, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07400001fa0901002a01210501a2080100", "emerald", 64, "enchanted_book", 1, 12, 1, 0.2), "book", 1), "sell", "stored_enchantments", map[string]any{"minecraft:sharpness": int32(5)}),
			stockOffer("a1081800019f07000000", "paper", 24, "emerald", 1, 16, 2, 0.05),
		}},
	})
}

func TestMerchantEquipmentDrawsParity(t *testing.T) {
	checkSeededMarkets(t, "GearMarket", []seededMarket{
		{"armorer", "plains", 4, 26, 178464, []merchantExample{
			stockPatch(stockOffer("9f071e0001e80701000d011c0200", "emerald", 30, "diamond_leggings", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:protection": int32(2)}),
			stockPatch(stockOffer("9f07100001e90701000d010b0100", "emerald", 16, "diamond_boots", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:fire_protection": int32(1)}),
		}},
		{"armorer", "plains", 5, 26, 178464, []merchantExample{
			stockPatch(stockOffer("9f07180001e60701000d011c0200", "emerald", 24, "diamond_helmet", 1, 3, 30, 0.2), "sell", "enchantments", map[string]any{"minecraft:protection": int32(2)}),
			stockPatch(stockOffer("9f07180001e70701000d011c0100", "emerald", 24, "diamond_chestplate", 1, 3, 30, 0.2), "sell", "enchantments", map[string]any{"minecraft:protection": int32(1)}),
		}},
		{"toolsmith", "plains", 3, 26, 219265, []merchantExample{
			stockPatch(stockOffer("9f07120001c00701000d01080200", "emerald", 18, "iron_shovel", 1, 3, 10, 0.2), "sell", "enchantments", map[string]any{"minecraft:efficiency": int32(2)}),
			stockOffer("f2071e00019f07000000", "flint", 30, "emerald", 1, 12, 20, 0.05),
		}},
		{"toolsmith", "plains", 4, 26, 178464, []merchantExample{
			stockPatch(stockOffer("9f07150001c50701000d01080200", "emerald", 21, "diamond_shovel", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:efficiency": int32(2)}),
			stockPatch(stockOffer("9f07140001c70701000d01080100", "emerald", 20, "diamond_axe", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:efficiency": int32(1)}),
		}},
		{"toolsmith", "plains", 5, 26, 246506, []merchantExample{
			stockPatch(stockOffer("9f071d0001c60701000d01080200", "emerald", 29, "diamond_pickaxe", 1, 3, 30, 0.2), "sell", "enchantments", map[string]any{"minecraft:efficiency": int32(2)}),
		}},
		{"weaponsmith", "plains", 1, 26, 685095, []merchantExample{
			stockOffer("9f07030001c207000000", "emerald", 3, "iron_axe", 1, 12, 1, 0.2),
			stockPatch(stockOffer("9f070a0001bf0701000d022102280200", "emerald", 10, "iron_sword", 1, 12, 1, 0.2), "sell", "enchantments", map[string]any{"minecraft:sharpness": int32(2), "minecraft:unbreaking": int32(2)}),
		}},
		{"weaponsmith", "plains", 4, 26, 219265, []merchantExample{
			stockPatch(stockOffer("9f071c0001c70701000d01080200", "emerald", 28, "diamond_axe", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:efficiency": int32(2)}),
			stockOffer("9e070100019f07000000", "diamond", 1, "emerald", 1, 12, 30, 0.05),
		}},
		{"weaponsmith", "plains", 5, 26, 246506, []merchantExample{
			stockPatch(stockOffer("9f07180001c40701000d01210200", "emerald", 24, "diamond_sword", 1, 3, 30, 0.2), "sell", "enchantments", map[string]any{"minecraft:sharpness": int32(2)}),
		}},
		{"armorer", "plains", 4, 0, 168344, []merchantExample{
			stockPatch(stockOffer("9f070f0001e90701000d011c0100", "emerald", 15, "diamond_boots", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:protection": int32(1)}),
			stockPatch(stockOffer("9f07180001e80701000d01280100", "emerald", 24, "diamond_leggings", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:unbreaking": int32(1)}),
		}},
		{"armorer", "plains", 4, 1, 639639, []merchantExample{
			stockPatch(stockOffer("9f07150001e80701000d01280100", "emerald", 21, "diamond_leggings", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:unbreaking": int32(1)}),
			stockPatch(stockOffer("9f07100001e90701000d01070100", "emerald", 16, "diamond_boots", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:depth_strider": int32(1)}),
		}},
		{"armorer", "plains", 4, 2, 488206, []merchantExample{
			stockPatch(stockOffer("9f07140001e80701000d011c0100", "emerald", 20, "diamond_leggings", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:protection": int32(1)}),
			stockPatch(stockOffer("9f071b0001e90701000d01090400", "emerald", 27, "diamond_boots", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:feather_falling": int32(4)}),
		}},
		{"armorer", "plains", 4, 3, 281017, []merchantExample{
			stockPatch(stockOffer("9f071b0001e90701000d010b0200", "emerald", 27, "diamond_boots", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:fire_protection": int32(2)}),
			stockPatch(stockOffer("9f071a0001e80701000d01280200", "emerald", 26, "diamond_leggings", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:unbreaking": int32(2)}),
		}},
		{"armorer", "plains", 4, 4, 656120, []merchantExample{
			stockPatch(stockOffer("9f07180001e80701000d0228011b0200", "emerald", 24, "diamond_leggings", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:projectile_protection": int32(2), "minecraft:unbreaking": int32(1)}),
			stockPatch(stockOffer("9f07130001e90701000d021c02090200", "emerald", 19, "diamond_boots", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:feather_falling": int32(2), "minecraft:protection": int32(2)}),
		}},
		{"armorer", "plains", 4, 5, 31647, []merchantExample{
			stockPatch(stockOffer("9f07190001e90701000d021c02090300", "emerald", 25, "diamond_boots", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:feather_falling": int32(3), "minecraft:protection": int32(2)}),
			stockPatch(stockOffer("9f071f0001e80701000d0228030b0200", "emerald", 31, "diamond_leggings", 1, 3, 15, 0.2), "sell", "enchantments", map[string]any{"minecraft:fire_protection": int32(2), "minecraft:unbreaking": int32(3)}),
		}},
		{"wandering_trader", "plains", 1, 3, 340934, []merchantExample{
			stockOffer("94040100019f07000000", "hay_block", 1, "emerald", 1, 2, 1, 0.05),
			stockOffer("eb090400019f07000000", "baked_potato", 4, "emerald", 1, 2, 1, 0.05),
			stockPatch(stockOffer("9f07140001c10701000d01080300", "emerald", 20, "iron_pickaxe", 1, 1, 1, 0.2), "sell", "enchantments", map[string]any{"minecraft:efficiency": int32(3)}),
			stockOffer("9f07010008a401000000", "emerald", 1, "jungle_log", 8, 4, 1, 0.05),
			stockOffer("9f07010002a502000000", "emerald", 1, "pale_moss_block", 2, 5, 1, 0.05),
			stockOffer("9f07010001ed01000000", "emerald", 1, "tall_dry_grass", 1, 12, 1, 0.05),
			stockOffer("9f070300019d02000000", "emerald", 3, "kelp", 1, 12, 1, 0.05),
			stockOffer("9f0705000150000000", "emerald", 5, "acacia_sapling", 1, 8, 1, 0.05),
			stockOffer("9f070100039402000000", "emerald", 1, "red_mushroom", 3, 4, 1, 0.05),
		}},
	})
}

func TestMerchantArcheryDrawsParity(t *testing.T) {
	checkSeededMarkets(t, "BowMarket", []seededMarket{
		{"fisherman", "plains", 3, 123, 787875, []merchantExample{
			stockOffer("bf080d00019f07000000", "salmon", 13, "emerald", 1, 16, 20, 0.05),
			stockPatch(stockOffer("9f070f0001ba0801000d01280200", "emerald", 15, "fishing_rod", 1, 3, 10, 0.2), "sell", "enchantments", map[string]any{"minecraft:unbreaking": int32(2)}),
		}},
		{"fletcher", "plains", 4, 123, 393582, []merchantExample{
			stockOffer("d1071800019f07000000", "feather", 24, "emerald", 1, 16, 30, 0.05),
			stockPatch(stockOffer("9f070e00019a0701000d021d011a0200", "emerald", 14, "bow", 1, 3, 15, 0.05), "sell", "enchantments", map[string]any{"minecraft:power": int32(2), "minecraft:punch": int32(1)}),
		}},
		{"fletcher", "plains", 5, 123, 787875, []merchantExample{
			stockPatch(stockOffer("9f07130001da0a01000d01190200", "emerald", 19, "crossbow", 1, 3, 15, 0.05), "sell", "enchantments", map[string]any{"minecraft:piercing": int32(2)}),
			stockOffer("84060800019f07000000", "tripwire_hook", 8, "emerald", 1, 12, 30, 0.05),
		}},
		{"fletcher", "plains", 5, 0, 311415, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07020005ab0a0100330107000000019b070500", "emerald", 2, "tipped_arrow", 5, 12, 30, 0.05), "arrow", 5), "sell", "potion_contents", map[string]any{"potion": "minecraft:long_invisibility"}),
			stockOffer("84060800019f07000000", "tripwire_hook", 8, "emerald", 1, 12, 30, 0.05),
		}},
		{"fletcher", "plains", 5, 1, 213352, []merchantExample{
			stockPatch(stockOffer("9f070a0001da0a01000d01190100", "emerald", 10, "crossbow", 1, 3, 15, 0.05), "sell", "enchantments", map[string]any{"minecraft:piercing": int32(1)}),
			stockOffer("84060800019f07000000", "tripwire_hook", 8, "emerald", 1, 12, 30, 0.05),
		}},
		{"fletcher", "plains", 5, 2, 223913, []merchantExample{
			stockPatch(stockOffer("9f07090001da0a01000d01190100", "emerald", 9, "crossbow", 1, 3, 15, 0.05), "sell", "enchantments", map[string]any{"minecraft:piercing": int32(1)}),
			stockPatch(stockSecond(stockOffer("9f07020005ab0a0100330129000000019b070500", "emerald", 2, "tipped_arrow", 5, 12, 30, 0.05), "arrow", 5), "sell", "potion_contents", map[string]any{"potion": "minecraft:long_slow_falling"}),
		}},
		{"fletcher", "plains", 5, 3, 593120, []merchantExample{
			stockPatch(stockSecond(stockOffer("9f07020005ab0a0100330126000000019b070500", "emerald", 2, "tipped_arrow", 5, 12, 30, 0.05), "arrow", 5), "sell", "potion_contents", map[string]any{"potion": "minecraft:long_weakness"}),
			stockOffer("84060800019f07000000", "tripwire_hook", 8, "emerald", 1, 12, 30, 0.05),
		}},
		{"fletcher", "plains", 5, 4, 837650, []merchantExample{
			stockPatch(stockOffer("9f070d0001da0a01000d021e01190200", "emerald", 13, "crossbow", 1, 3, 15, 0.05), "sell", "enchantments", map[string]any{"minecraft:piercing": int32(2), "minecraft:quick_charge": int32(1)}),
			stockPatch(stockSecond(stockOffer("9f07020005ab0a0100330114000000019b070500", "emerald", 2, "tipped_arrow", 5, 12, 30, 0.05), "arrow", 5), "sell", "potion_contents", map[string]any{"potion": "minecraft:long_turtle_master"}),
		}},
		{"fletcher", "plains", 5, 5, 617218, []merchantExample{
			stockPatch(stockOffer("9f07140001da0a01000d0228021e0100", "emerald", 20, "crossbow", 1, 3, 15, 0.05), "sell", "enchantments", map[string]any{"minecraft:quick_charge": int32(1), "minecraft:unbreaking": int32(2)}),
			stockPatch(stockSecond(stockOffer("9f07020005ab0a0100330122000000019b070500", "emerald", 2, "tipped_arrow", 5, 12, 30, 0.05), "arrow", 5), "sell", "potion_contents", map[string]any{"potion": "minecraft:strength"}),
		}},
	})
}

func TestMerchantLeatherDrawsParity(t *testing.T) {
	checkSeededMarkets(t, "DyeMarket", []seededMarket{
		{"leatherworker", "plains", 1, 123, 960012, []merchantExample{
			stockPatch(stockOffer("9f07030001d80701002c00a04e5300", "emerald", 3, "leather_leggings", 1, 12, 1, 0.2), "sell", "dyed_color", int32(10505811)),
			stockPatch(stockOffer("9f07070001d70701002c00b7595600", "emerald", 7, "leather_chestplate", 1, 12, 1, 0.2), "sell", "dyed_color", int32(12015958)),
		}},
		{"leatherworker", "plains", 2, 123, 960012, []merchantExample{
			stockPatch(stockOffer("9f07050001d60701002c00a04e5300", "emerald", 5, "leather_helmet", 1, 12, 5, 0.2), "sell", "dyed_color", int32(10505811)),
			stockPatch(stockOffer("9f07040001d90701002c00b7595600", "emerald", 4, "leather_boots", 1, 12, 5, 0.2), "sell", "dyed_color", int32(12015958)),
		}},
		{"leatherworker", "plains", 3, 123, 565384, []merchantExample{
			stockOffer("830a0900019f07000000", "rabbit_hide", 9, "emerald", 1, 12, 20, 0.05),
			stockPatch(stockOffer("9f07070001d70701002c00d0545500", "emerald", 7, "leather_chestplate", 1, 12, 1, 0.2), "sell", "dyed_color", int32(13653077)),
		}},
		{"leatherworker", "plains", 4, 123, 565384, []merchantExample{
			stockOffer("94070400019f07000000", "turtle_scute", 4, "emerald", 1, 12, 30, 0.05),
			stockPatch(stockOffer("9f070600018a0a01002c00d0545500", "emerald", 6, "leather_horse_armor", 1, 12, 15, 0.2), "sell", "dyed_color", int32(13653077)),
		}},
		{"leatherworker", "plains", 5, 123, 565384, []merchantExample{
			stockOffer("9f07060001e106000000", "emerald", 6, "saddle", 1, 12, 30, 0.2),
			stockPatch(stockOffer("9f07050001d60701002c00d0545500", "emerald", 5, "leather_helmet", 1, 12, 5, 0.2), "sell", "dyed_color", int32(13653077)),
		}},
		{"leatherworker", "plains", 1, 0, 363234, []merchantExample{
			stockPatch(stockOffer("9f07070001d70701002c00d7833100", "emerald", 7, "leather_chestplate", 1, 12, 1, 0.2), "sell", "dyed_color", int32(14123825)),
			stockPatch(stockOffer("9f07030001d80701002c008932b800", "emerald", 3, "leather_leggings", 1, 12, 1, 0.2), "sell", "dyed_color", int32(8991416)),
		}},
		{"leatherworker", "plains", 1, 1, 196474, []merchantExample{
			stockPatch(stockOffer("9f07030001d80701002c00ac41bf00", "emerald", 3, "leather_leggings", 1, 12, 1, 0.2), "sell", "dyed_color", int32(11289023)),
			stockPatch(stockOffer("9f07070001d70701002c0099d9ec00", "emerald", 7, "leather_chestplate", 1, 12, 1, 0.2), "sell", "dyed_color", int32(10082796)),
		}},
		{"leatherworker", "plains", 1, 2, 458375, []merchantExample{
			stockPatch(stockOffer("9f07030001d80701002c00a9639a00", "emerald", 3, "leather_leggings", 1, 12, 1, 0.2), "sell", "dyed_color", int32(11101082)),
			stockOffer("95080600019f07000000", "leather", 6, "emerald", 1, 16, 2, 0.05),
		}},
		{"leatherworker", "plains", 1, 3, 555682, []merchantExample{
			stockPatch(stockOffer("9f07070001d70701002c00519f4500", "emerald", 7, "leather_chestplate", 1, 12, 1, 0.2), "sell", "dyed_color", int32(5349189)),
			stockOffer("95080600019f07000000", "leather", 6, "emerald", 1, 16, 2, 0.05),
		}},
		{"leatherworker", "plains", 1, 4, 906066, []merchantExample{
			stockPatch(stockOffer("9f07030001d80701002c00a0a7a800", "emerald", 3, "leather_leggings", 1, 12, 1, 0.2), "sell", "dyed_color", int32(10528680)),
			stockPatch(stockOffer("9f07070001d70701002c0053276c00", "emerald", 7, "leather_chestplate", 1, 12, 1, 0.2), "sell", "dyed_color", int32(5449580)),
		}},
		{"leatherworker", "plains", 1, 5, 59850, []merchantExample{
			stockPatch(stockOffer("9f07030001d80701002c00e2937d00", "emerald", 3, "leather_leggings", 1, 12, 1, 0.2), "sell", "dyed_color", int32(14848893)),
			stockOffer("95080600019f07000000", "leather", 6, "emerald", 1, 16, 2, 0.05),
		}},
	})
}

func TestMerchantUnavailableMapsParity(t *testing.T) {
	checkSeededMarkets(t, "MapMarket", []seededMarket{
		{"cartographer", "plains", 2, 123, 84704, []merchantExample{
			stockOffer("b4030b00019f07000000", "glass_pane", 11, "emerald", 1, 12, 10, 0.05),
		}},
		{"cartographer", "plains", 3, 123, 975330, []merchantExample{
			stockOffer("a7080100019f07000000", "compass", 1, "emerald", 1, 12, 20, 0.05),
		}},
		{"cartographer", "plains", 5, 123, 504918, []merchantExample{
			stockOffer("9f07080001e10a000000", "emerald", 8, "globe_banner_pattern", 1, 12, 30, 0.05),
		}},
	})
}
