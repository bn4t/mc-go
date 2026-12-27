//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

// A missing source can suppress a continuation without any System Chat.
// Keep the owner receipt inside capture for those commands too.
func checkItemCommandRows(t *testing.T, prefix string, count int, digest string, setup func(*combatClock) []string) {
	t.Helper()
	var reference []string
	runHiveClock(t, "AnySlot", func(d *combatClock) {
		t := d.t
		before := d.now()
		inputs := setup(d)
		if len(inputs) != count {
			t.Fatalf("got %d commands want %d", len(inputs), count)
		}
		var rows []string
		for _, input := range inputs {
			cmd := prefix + input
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
			row := fmt.Sprintf("%s | %v", input, replies)
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
		}
		checkHiveRows(t, t.Name(), rows, digest)
		reference = rows
		if d.now() != before {
			t.Fatal("time moved")
		}
	})
}
func TestExecuteItemTargetsParity(t *testing.T) {
	checkItemCommandRows(t, "execute ", 189, "0c4f0afca613b312587e31f1f93e34ca3e3ed224b85a9039f77ebfa787046e26", func(d *combatClock) []string {
		d.command("item replace entity @s weapon.mainhand with stick[custom_data={key:3,other:4}] 3", "commands.item.entity.set.success.single")
		d.command("item replace entity @s weapon.offhand with apple 2", "commands.item.entity.set.success.single")
		d.command("item replace entity @s hotbar.1 with oak_planks 5", "commands.item.entity.set.success.single")
		d.command("setblock 8 -59 8 chest{Items:[{Slot:0b,id:'minecraft:stone',count:2},{Slot:7b,id:'minecraft:apple',count:8}]}", "commands.setblock.success")
		d.command("summon zombie 11 -59 8 {Tags:[ShelfWear],NoAI:1b,PersistenceRequired:1b}", "commands.summon.success")
		const mob = "@e[tag=ShelfWear,limit=1]"
		d.command("item replace entity "+mob+" weapon.mainhand with carrot 6", "commands.item.entity.set.success.single")
		d.command("scoreboard objectives add Results dummy", "commands.scoreboard.objectives.add.success")
		d.command("scoreboard players set @s Results 71", "commands.scoreboard.players.set.success.single")
		var inputs []string
		for _, selector := range []string{
			"@e[tag=MissingShelf]",
			"NoShelf",
			"@a[name=Nobody]",
			"00000000-0000-0000-0000-000000000000",
			"@s",
			"AnySlot",
			"@e[type=player]",
			"@e[tag=ShelfWear]",
			"@e[type=zombie]",
			"@e[type=player,limit=1]",
		} {
			for _, pre := range []string{"if", "unless"} {
				for _, pred := range []string{"*", "minecraft:apple", "* run data get entity @s SelectedItemSlot", "apple run data get entity @s SelectedItemSlot"} {
					inputs = append(inputs, pre+" items entity "+selector+" weapon.* "+pred)
				}
			}
		}
		for _, pred := range []string{"*", "apple", "invalid:missing"} {
			inputs = append(inputs, "if items block 9 -59 8 container.0 "+pred, "if items block 8 -59 8 container.53 "+pred)
		}

		for _, area := range []string{
			"block 9 -59 8 container.*",
			"block 8 -59 8 container.53",
			"block 8 -59 8 armor.head",
			"block 8 -59 8 container.*",
			"block 2000000 -59 8 container.0",
			"block 8 -800 8 container.0",
			"entity @e[tag=MissingShelf] weapon.mainhand",
			"entity @s weapon.*",
			"entity @e[type=zombie] weapon.*",
			"entity @e[type=zombie] armor.*",
			"entity @e[tag=MissingShelf] inventory.*",
		} {
			for _, pre := range []string{"if", "unless"} {
				inputs = append(inputs, pre+" items "+area+" *", pre+" items "+area+" * run data get entity @s SelectedItemSlot")
			}
			inputs = append(inputs, "store result score @s Results if items "+area+" *", "if score @s Results matches 0", "if score @s Results matches 71", "if items "+area+" invalid:missing")
		}
		for _, source := range []string{"@s", "@e[tag=ShelfWear]", "@e[type=zombie]", "@e[type=player]", "@e[type=zombie,limit=1]"} {
			for _, name := range []string{"*", "apple", "carrot"} {
				inputs = append(inputs, "as "+source+" if items entity @s weapon.* "+name)
			}
		}

		return inputs
	})
}
func TestExecuteItemVehicleCargoParity(t *testing.T) {
	checkItemCommandRows(t, "execute ", 105, "e94b261615a63153e78dab8c89366b555cf84f8170a4bfdf4885fb3c43671b24", func(d *combatClock) []string {
		for i, typ := range []string{"chest_minecart", "hopper_minecart", "oak_chest_boat", "bamboo_chest_raft"} {
			d.command(fmt.Sprintf("summon %s %d -59 12 {Tags:[Cargo,Box%d],NoGravity:1b,Enabled:0b,Items:[{Slot:0b,id:'minecraft:stick',count:%d},{Slot:4b,id:'minecraft:gold_ingot',count:3}]}", typ, 5+i*2, i, i+1), "commands.summon.success")
		}
		var inputs []string
		for _, sel := range []string{
			"@e[tag=Box0]",
			"@e[tag=Box1]",
			"@e[tag=Box2]",
			"@e[tag=Box3]",
			"@e[tag=Cargo]",
			"@e[type=chest_minecart]",
			"@e[type=hopper_minecart]",
		} {
			for _, slot := range []string{
				"container.0 *",
				"container.4 *",
				"container.5 *",
				"container.53 *",
				"container.* *",
				"container.* stick",
				"container.* gold_ingot",
				"container.* *[count=3]",
				"weapon.* *",
				"armor.* *",
				"hotbar.* *",
				"inventory.* *",
				"container.* *[count=3] run data get entity @s SelectedItemSlot",
			} {
				inputs = append(inputs, "if items entity "+sel+" "+slot)
			}
			inputs = append(inputs, "unless items entity "+sel+" container.* *", "as "+sel+" if items entity @s container.* *")
		}

		return inputs
	})
}
