//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

func TestItemSlotAliasesParity(t *testing.T) {
	checkPlayerCommandRows(t, "", 252, "15bcece7e4926a30c5c295119d26e58d6265535129ace3a55da90cec83aefab8", func(d *combatClock) []string {
		d.command("setblock 8 -59 8 chest", "commands.setblock.success")
		d.command("summon zombie 11 -59 8 {Tags:[ShelfWear],UUID:[I;111,222,333,444],NoAI:1b,PersistenceRequired:1b}", "commands.summon.success")
		var inputs []string
		for _, part := range []string{"block 8 -59 8", "entity @s", "entity @e[tag=ShelfWear,limit=1]"} {
			for i, slot := range []string{
				"contents",
				"weapon",
				"weapon.mainhand",
				"weapon.offhand",
				"horse.0",
				"horse.*",
				"horse.14",
				"horse.15",
				"horse.saddle",
				"armor.body",
				"armor.saddle",
				"saddle",
				"player.cursor",
				"player.crafting.0",
				"container.0",
				"container.00",
				"container.01",
				"container.010",
				"inventory.00",
				"hotbar.01",
				"horse.01",
				"enderchest.00",
				"player.crafting.00",
				"container.*",
				"weapon.*",
				"bad.slot",
			} {
				inputs = append(inputs, fmt.Sprintf("item replace %s %s with stick %d", part, slot, 1+i), "execute if items "+part+" "+slot+" stick")
			}
		}
		for _, part := range []string{"block 8 -59 8", "entity @s"} {
			for _, slot := range []string{
				"contents",
				"weapon",
				"horse.*",
				"container.*",
				"weapon.*",
				"armor.*",
				"inventory.*",
				"hotbar.*",
				"enderchest.*",
				"player.crafting.*",
				"bad.slot",
				"container.00",
			} {
				inputs = append(inputs,
					"item modify "+part+" "+slot+" {function:'set_count',count:4}",
					"item replace entity @s hotbar.5 from "+part+" "+slot,
					"item replace "+part+" "+slot+" from entity @s hotbar.5",
					"loot replace "+part+" "+slot+" 1 loot minecraft:blocks/dirt")
			}
		}

		return inputs
	})
}
