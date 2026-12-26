//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Retain the full typed reply, including the hover and the error cursor.
// A no-op can still succeed and should not consume a slot revision.
func TestModifyDamageParity(t *testing.T) {
	var reference [][]string
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		d.command("scoreboard objectives add modifyTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock("modifyTime")
		d.extra = []int32{server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory}
		var current [][]string
		for i, tc := range []struct {
			item, modifier string
			invalid        bool
			slot           string
		}{
			{`iron_sword`, `{function:"minecraft:set_damage",damage:0.5}`, false, "0004002401bf070100037d"},
			{`iron_sword[damage=40]`, `{function:"minecraft:set_damage",damage:0.5}`, false, "0008002401bf070100037d"},
			{`iron_sword[max_damage=9]`, `{function:"minecraft:set_damage",damage:0.5}`, false, "000c002401bf07020002090304"},
			{`iron_sword[max_damage=9,damage=5]`, `{function:"minecraft:set_damage",damage:0.5}`, false, "0010002401bf07020002090304"},
			{`iron_sword[!damage]`, `{function:"minecraft:set_damage",damage:0.5}`, false, ""},
			{`iron_sword[!max_damage,damage=25]`, `{function:"minecraft:set_damage",damage:0.5}`, false, ""},
			{`iron_sword[unbreakable={},damage=11]`, `{function:"minecraft:set_damage",damage:0.5}`, false, ""},
			{`stick`, `{function:"minecraft:set_damage",damage:0.5}`, false, ""},
			{`stick[damage=2]`, `{function:"minecraft:set_damage",damage:0.5}`, false, ""},
			{`stick[max_stack_size=1,max_damage=55]`, `{function:"minecraft:set_damage",damage:0.5}`, false, ""},
			{`stick[max_stack_size=1,max_damage=55,damage=0]`, `{function:"minecraft:set_damage",damage:0.5}`, false, "0026002401ce07030001010237031b"},
			{`stick[max_stack_size=1,max_damage=55,damage=11,unbreakable={}]`, `{function:"minecraft:set_damage",damage:0.5}`, false, ""},
			{`elytra[max_damage=1]`, `{function:"minecraft:set_damage",damage:0.5}`, false, ""},
			{`elytra[max_damage=2147483647,damage=55]`, `{function:"minecraft:set_damage",damage:0.5}`, false, "0030002401fa06020002ffffffff07038080808004"},
			{`leather_helmet[damage=53]`, `{function:"minecraft:set_damage",damage:0.5}`, false, "0034002401d6070100031b"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0}`, false, "0038002401bf07010003fa01"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:-1f}`, false, "003c002401bf07010003fa01"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:1.25}`, false, "0040002401bf070000"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:1}`, false, "0044002401bf070000"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0.999}`, false, "0048002401bf070000"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0.8}`, false, "004c002401bf0701000331"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0.2}`, false, "0050002401bf07010003c801"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0.02}`, false, "0054002401bf07010003f501"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0.98}`, false, "0058002401bf0701000304"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0.25,add:1b}`, false, "005c002401bf070100034a"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:-0.25,add:true}`, false, "0060002401bf07010003c701"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:-1,add:true}`, false, "0064002401bf07010003fa01"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:1,add:false}`, false, "0068002401bf070000"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0,add:true}`, false, ""},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0.5,add:2}`, false, "006f002401bf070100030b"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0.75,unused:0}`, false, "0073002401bf070100033e"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:0.4,conditions:[]}`, false, "0077002401bf070100039601"},
			{`iron_sword[damage=137]`, `{function:"minecraft:set_damage",damage:{type:'minecraft:constant',value:0.5}}`, false, "007b002401bf070100037d"},
			{`elytra[max_damage=2147483647]`, `{function:"minecraft:set_damage",damage:0}`, false, "007f002401fa06020002ffffffff0703ffffffff07"},
			{`elytra[max_damage=2147483647]`, `{function:"minecraft:set_damage",damage:-1}`, false, "008301002401fa06020002ffffffff0703ffffffff07"},
			{`iron_sword[max_damage=100,damage=140]`, `{function:"minecraft:set_damage",damage:0.5,add:true}`, false, "008701002401bf07020002640332"},
			{`stick[max_stack_size=1,max_damage=55,damage=5]`, `{function:"minecraft:set_damage",damage:1}`, false, "008b01002401ce070300010102370300"},
			{`stick[max_stack_size=1,max_damage=55,damage=0]`, `{function:"minecraft:set_damage",damage:1}`, false, ""},
			{`stick[max_stack_size=1,max_damage=55,damage=11]`, `{function:"minecraft:set_damage",damage:0.1,add:true}`, false, "009201002401ce070300010102370305"},
			{`iron_sword[damage=18]`, `{function:"set_damage"}`, true, ""},
			{`iron_sword[damage=18]`, `{function:"set_damage",damage:"n"}`, true, ""},
			{`iron_sword[damage=18]`, `{function:"set_damage",damage:0.1,add:"false"}`, true, ""},
			{`iron_sword[damage=18]`, `{function:"set_damage",damage:true}`, false, "009f01002401bf070000"},
			{`iron_sword[damage=18]`, `[{function:"set_damage",damage:0.8}]`, false, "00a301002401bf0701000331"},
			{`iron_sword[damage=18]`, `[{function:"set_damage",damage:0.3},{function:"set_damage",damage:0.1,add:true}]`, false, "00a701002401bf070100039601"},
			{`iron_sword[damage=18]`, `[{function:"set_damage",damage:0.5},{function:"set_damage",damage:1.0}]`, false, "00ab01002401bf070000"},
			{`iron_pickaxe`, `{function:"set_damage",damage:1.0}`, false, ""},
			{`iron_pickaxe`, `{function:"set_damage",damage:9}`, false, ""},
			{`iron_pickaxe[damage=125]`, `{function:"set_damage",damage:0.5,conditions:[]}`, false, ""},
			{`iron_pickaxe[damage=125]`, `[{function:"set_damage",damage:1},{function:"set_damage",damage:0.5}]`, false, ""},
			{`iron_pickaxe`, `{function:"set_damage",damage:0.5,conditions:[]}`, false, "00bb01002401c1070100037d"},
		} {
			d.observe = nil
			_ = d.capture("clear @s")
			d.command("item replace entity @s hotbar.0 with "+tc.item, "commands.item.entity.set.success.single")
			d.waitPlayerFrames("modifyTime", 2)
			var slots []string
			d.observe = func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayContainerSlot:
					slots = append(slots, fmt.Sprintf("%x", p.Data))
				case server.IDPlaySetPlayerInventory:
					t.Fatalf("%d inventory %x", i, p.Data)
				}
			}
			var got []string
			read := func(cmd string, keys ...string) {
				t.Helper()
				var seen []string
				for _, p := range d.capture(cmd) {
					if p.ID != server.IDPlaySystemChatCB {
						continue
					}
					data := fmt.Sprintf("%#x:%s", p.ID, p.Data)
					key := chatKey(p.Data)
					if k, _, ok := componentArgs(data); ok {
						key = k
					}
					seen = append(seen, key)
					v, ok := componentTree(data, true)
					if !ok {
						t.Fatalf("%d %s feedback %x", i, cmd, p.Data)
					}
					got = append(got, v)
				}
				if !slices.Equal(seen, keys) {
					t.Fatalf("%d %s keys %v want %v", i, cmd, seen, keys)
				}
			}
			cmd := "item modify entity @s hotbar.0 " + tc.modifier
			if tc.invalid {
				read(cmd, "argument.resource_or_id.failed_to_parse", "literal")
			} else {
				read(cmd, "commands.item.entity.set.success.single")
			}
			d.waitPlayerFrames("modifyTime", 2)
			read("data get entity @s SelectedItem", "commands.data.entity.query")
			var want []string
			if tc.slot != "" {
				want = []string{tc.slot}
			}
			if !slices.Equal(slots, want) {
				t.Errorf("%d %s slots %v want %v", i, tc.item, slots, want)
			}
			if reference != nil && !slices.Equal(got, reference[i]) {
				for j, v := range got {
					if v != reference[i][j] {
						t.Errorf("%d %s reply %d %s want %s", i, tc.item, j, v, reference[i][j])
					}
				}
			}
			current = append(current, got)
		}
		if reference == nil {
			reference = current
		}
	})
}

func TestCopyDamageParity(t *testing.T) {
	var reference []string
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		var replies []string
		cmd := func(line, key string) {
			t.Helper()
			args := relReplies(t, d, line, key)[0]
			if len(args) == 0 {
				t.Fatalf("%s missing arguments", line)
			}
			// Compare the item or data component. The stand has a new
			// identity in each world.
			value := renderNBT(args[len(args)-1], true)
			if reference != nil && reference[len(replies)] != value {
				t.Errorf("%s got %s want %s", line, value, reference[len(replies)])
			}
			replies = append(replies, value)
		}
		const entity = "commands.item.entity.set.success.single"
		const block = "commands.item.block.set.success"
		const equipment = "commands.data.entity.query"
		const contents = "commands.data.block.query"
		d.command("setblock 2 -60 10 barrel", "commands.setblock.success")
		d.command("summon armor_stand 4.5 -60 9.5 {Tags:[patchgear],NoGravity:1b}", "commands.summon.success")
		const stand = "@e[tag=patchgear,limit=1]"
		const half = ` {function:"set_damage",damage:0.5}`
		const increase = ` {function:"minecraft:set_damage",damage:0.2,add:true}`
		const pair = ` [{function:"set_damage",damage:0.25},{function:"set_damage",damage:0.125,add:true}]`
		const repair = ` {function:"set_damage",damage:1}`

		for _, item := range []string{`iron_sword[damage=10]`,
			`iron_sword[max_damage=9]`,
			`stick[max_stack_size=1,max_damage=55,damage=0]`,
			`elytra[damage=10,unbreakable={}]`,
			`iron_sword[!damage]`,
			`iron_sword[!max_damage,damage=19]`,
			`stick[max_stack_size=1,max_damage=55]`,
			`diamond_pickaxe[damage=1,repair_cost=3]`,
			`iron_sword[max_damage=21,damage=20]`,
			`stone`,
			`iron_sword[damage=4,max_damage=5,repair_cost=4]`,
			`stick[damage=13,max_damage=50,max_stack_size=1]`} {
			_ = d.capture("clear @s")
			d.command("item replace entity @s hotbar.0 with "+item, entity)
			cmd("item replace block 2 -60 10 container.0 from entity @s hotbar.0"+half, block)
			cmd("data get block 2 -60 10 Items[0]", contents)
			cmd("item replace entity "+stand+" weapon.mainhand from block 2 -60 10 container.0"+increase, entity)
			cmd("data get entity "+stand+" equipment.mainhand", equipment)
			cmd("item modify block 2 -60 10 container.0"+pair, block)
			cmd("data get block 2 -60 10 Items[0]", contents)
			cmd("item replace entity @s hotbar.1 from entity "+stand+" weapon.mainhand"+repair, entity)
			cmd("data get entity @s Inventory", equipment)
			cmd("data get entity "+stand+" equipment.mainhand", equipment)
		}
		if reference == nil {
			reference = replies
		}
	})
}
