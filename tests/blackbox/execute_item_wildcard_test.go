//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

func TestExecuteItemWildcardParity(t *testing.T) {
	var reference []string
	runHiveClock(t, "AnySlot", func(d *combatClock) {
		t := d.t
		d.command("item replace entity @s weapon.mainhand with stick[custom_data={key:3,other:4}] 3", "commands.item.entity.set.success.single")
		d.command("item replace entity @s weapon.offhand with apple 2", "commands.item.entity.set.success.single")
		d.command("item replace entity @s hotbar.1 with oak_planks 5", "commands.item.entity.set.success.single")
		d.command("setblock 8 -59 8 chest{Items:[{Slot:0b,id:'minecraft:stone',count:2},{Slot:7b,id:'minecraft:apple',count:8}]}", "commands.setblock.success")
		d.command("summon zombie 11 -59 8 {Tags:[ShelfWear],NoAI:1b,PersistenceRequired:1b}", "commands.summon.success")
		const mob = "@e[tag=ShelfWear,limit=1]"
		d.command("item replace entity "+mob+" weapon.mainhand with carrot 6", "commands.item.entity.set.success.single")
		before := d.now()
		inputs := []string{
			"if items block 8 -59 8 container.0 *",
			"if items block 8 -59 8 container.1 *",
			"unless items block 8 -59 8 container.1 *",
			"unless items block 8 -59 8 container.7 *",
			"if items block 8 -59 8 container.* *",
			"if items block 8 -59 8 container.* *[count=2]",
			"if items block 8 -59 8 container.* *[minecraft:count=8]",
			"if items block 8 -59 8 container.* *[count=7]",
			"if items block 8 -59 8 container.* *[count~{min:3}]",
			"if items entity @s weapon.* *",
			"if items entity @s hotbar.* *",
			"if items entity @s inventory.* *",
			"unless items entity @s armor.* *",
			"if items entity @s weapon.mainhand *",
			"if items entity @s weapon.offhand *[count=2]",
			"if items entity " + mob + " weapon.mainhand *",
			"if items entity " + mob + " weapon.* *[count=6]",
		}
		const hand = "if items entity @s weapon.mainhand "
		for _, arg := range []string{
			"*[]",
			"*[count=3]",
			"*[count=4]",
			"*[!count=4]",
			"*[!count=3]",
			"*[custom_data]",
			"*[!custom_data]",
			"*[custom_data~{key:3}]",
			"*[custom_data~{key:9}]",
			"*[custom_data={key:3}]",
			"*[custom_data={other:4,key:3}]",
			"*[count=3,custom_data~{key:3}]",
			"*[count=4|count=3]",
			"*[count=1|count=7]",
			"*[minecraft:custom_data~{key:3}]",
			"*[damage]",
			"*[!damage]",
			"*[count=3] run data get entity @s SelectedItemSlot",
			"minecraft:*",
			"*bad",
			"**",
			"#*",
			"*[count=]",
			"*[unknown_test]",
			"*[",
		} {
			inputs = append(inputs, hand+arg)
		}
		for _, arg := range []string{
			"* ",
			"*  ",
			"*[] ",
			"*[]  ",
			"stick ",
			"#planks ",
			"* []",
			"* [count=3]",
			"* [count=2|count=3]",
			"*  [count=bad]",
			"*   [count=]",
			"*  [ count = 3  ",
			"*[count=3]  run data get entity @s SelectedItemSlot",
			"*[count=2|count=3] ",
			"* [count=3]  ",
			"*  [count=3]x",
			"* [  ]foo",
		} {
			inputs = append(inputs, hand+arg)
		}
		if len(inputs) != 59 {
			t.Fatalf("got %d commands", len(inputs))
		}
		var rows []string
		for _, input := range inputs {
			cmd := "execute " + input
			var replies []string
			for _, f := range d.capture(cmd) {
				if f.ID != server.IDPlaySystemChatCB {
					continue
				}
				tree, ok := componentTree(fmt.Sprintf("%#x:%s", f.ID, f.Data), true)
				if !ok {
					t.Fatalf("%s undecoded %x", cmd, f.Data)
				}
				replies = append(replies, tree)
			}
			if len(replies) == 0 {
				t.Fatal("no receipt for", cmd)
			}
			row := fmt.Sprintf("%s | %v", input, replies)
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
		}
		checkHiveRows(t, "Item selectors and alternatives", rows, "86796d5677f52262de621f49fb7fa5a7e7ed506114b4db10ec53e249aa4568d4")
		reference = rows
		if d.now() != before {
			t.Fatal("time moved")
		}
	})
}
