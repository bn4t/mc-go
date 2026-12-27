//go:build blackbox

package blackbox

import "testing"

// Exercise each ambiguous ending directly and after matching and
// nonmatching item predicates. A failed fork still parses the command.
func TestCommandTrailingSpacesParity(t *testing.T) {
	checkPlayerCommandRows(t, "", 113, "c24a561f4a1b0761aab690247876374b80fd296df25bf9481ecd21db37d482cc", func(d *combatClock) []string {
		d.command("item replace entity @s weapon.mainhand with stick[custom_data={key:3,other:4}] 3", "commands.item.entity.set.success.single")
		d.command("setblock 8 -59 8 chest{Items:[{Slot:0b,id:'minecraft:stone',count:2},{Slot:7b,id:'minecraft:apple',count:8}]}", "commands.setblock.success")
		var inputs []string
		const ok = "execute if items entity @s weapon.mainhand *[count=3] run "
		const miss = "execute if items entity @s weapon.mainhand *[count=9] run "
		for _, verb := range []string{
			"data get entity @s SelectedItemSlot",
			"data get entity @s SelectedItemSlot 3",
			"data get block 8 -59 8 Items[0].id",
			"data get block 8 -59 8 Items[0].count 2",
			"data get block 8 -59 8 Items[0].count nope",
			"execute if loaded 8 -59 8",
			"execute if items block 8 -59 8 container.0 *",
			"time query day",
			"time query gametime",
			"time query day x",
			"scoreboard objectives list",
			"setblock 7 -59 8 stone",
		} {
			for _, prefix := range []string{"", ok, miss} {
				for _, trail := range []string{" ", "  ", "   "} {
					inputs = append(inputs, prefix+verb+trail)
				}
			}
		}
		// The earlier malformed placements must leave this block untouched.
		inputs = append(inputs,
			"execute if block 7 -59 8 air",
			ok+"data get entity @s SelectedItemSlot",
			miss+"data get entity @s SelectedItemSlot",
			ok+"execute if items block 8 -59 8 container.0 *",
			miss+"execute if items block 8 -59 8 container.0 *",
		)

		return inputs
	})
}
