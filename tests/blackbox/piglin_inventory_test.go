package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/server"
)

func TestPiglinInventoryParity(t *testing.T) {
	// A count can be valid in an item save but too large for one
	// inventory slot. Use two separately measured phases per subject.
	stack := func(id string, count int) map[string]any {
		return map[string]any{"id": "minecraft:" + id, "count": float64(count)}
	}
	nug := func(n int) map[string]any { return stack("gold_nugget", n) }
	stone := func(n int) map[string]any { return stack("stone", n) }
	repair := func(n int) map[string]any {
		m := stone(n)
		m["components"] = map[string]any{"minecraft:repair_cost": float64(7)}
		return m
	}
	list := func(items ...map[string]any) []map[string]any { return items }
	number := func(n string) string { return `{id:"minecraft:gold_nugget",count:` + n + "}" }
	single := func(n string) string { return "[" + number(n) + "]" }
	pair := func(a, b string) string { return "[" + number(a) + "," + number(b) + "]" }
	const repaired = `{id:"minecraft:stone",count:2,components:{"minecraft:repair_cost":7}}`
	const boots = `{id:"minecraft:iron_boots",count:3}`
	plain := list(stone(13))
	type inventory = []map[string]any
	type row struct {
		flag, items string
		hunt        int
		want        inventory
		edit        string
		afterHunt   int
		after       inventory
	}
	cases := []row{
		{"", "[]", 0, nil, "remove %s CannotHunt", 0, plain},
		{"1b", pair("63", "4"), 1, list(nug(64), nug(3)), "remove %s Inventory", 1, plain},
		{"2b", pair("70", "6"), 1, list(nug(64), nug(6)), "merge %s {Inventory:[]}", 1, nil},
		{"-1b", pair("1", "100"), 1, list(nug(2)), "merge %s {Inventory:[1,2]}", 1, nil},
		{"1", single("127"), 1, list(nug(1)), "merge %s {Inventory:{}}", 1, plain},
		{"3s", single("128"), 1, list(nug(1)), "modify %s Inventory[0].count set value 0", 1, list(stone(1))},
		{"3.5d", single("0"), 1, list(nug(1)), `merge %s {CannotHunt:"true"}`, 0, plain},
		{"0.6f", single("4s"), 0, list(nug(4)), "merge %s {CannotHunt:0b}", 0, plain},
		{"true", single("3.5f"), 1, list(nug(3)), "merge %s {Inventory:" + single("17") + "}", 1, list(nug(17))},
		{"false", single(`"8"`), 0, list(nug(1)), "merge %s {Inventory:[{}]}", 1, nil},
		{`"true"`, "[" + boots + "," + boots + "]", 0, list(stack("iron_boots", 1), stack("iron_boots", 1)), "remove %s Inventory[0]", 1, nil},
		{"{}", "[" + repaired + `,{id:"minecraft:stone",count:4},` + repaired + "]", 0, list(repair(4), stone(4)), "merge %s {Inventory:[" + repaired + "]}", 1, list(repair(2))},
		{"[9]", "{}", 0, nil, "merge %s {Inventory:" + single("65") + "}", 1, list(nug(64))},
		{"127b", "[1,2,3]", 1, nil, "merge %s {Inventory:" + single("127") + "}", 1, list(nug(1))},
		{"128", `[{id:"minecraft:nothing",count:3}]`, 1, nil, "merge %s {Inventory:" + single("255") + "}", 1, list(nug(1))},
		{"-1.5f", `[{id:"minecraft:stone",count:12b}]`, 1, list(stone(12)), "merge %s {Inventory:" + single("99") + "}", 1, list(nug(64))},
	}
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Pickup")}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Pickup")
			c := &combatClock{t: t, peer: peer}
			c.freezeAt(4, .5, -50, 15.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true, {-1, 1}: true, {0, 1}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("difficulty normal", "")
			check := func(i int, phase string, hunt int, expected inventory) {
				t.Helper()
				args := c.command(fmt.Sprintf("data get entity @e[tag=pg%d,limit=1]", i), "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("piglin %d no data", i)
				}
				reader := snbtReader{s: mobKBComponentTextBB(args[1])}
				data, _ := reader.value().(map[string]any)
				stacks, ok := data["Inventory"].([]any)
				if reader.truncated || data["CannotHunt"] != float64(hunt) || !ok || len(stacks) != len(expected) {
					t.Fatalf("%s %d hunt %v inventory %v, want %d %v", phase, i, data["CannotHunt"], data["Inventory"], hunt, expected)
				}
				for j, it := range expected {
					if !reflect.DeepEqual(it, stacks[j]) {
						t.Fatalf("%s %d slot %d got %v want %v", phase, i, j, stacks[j], it)
					}
				}
			}
			for i, p := range cases {
				flag := ""
				if p.flag != "" {
					flag = ",CannotHunt:" + p.flag
				}
				c.command(fmt.Sprintf(`summon piglin %.1f -50 %.1f {Tags:["pg%d"],NoAI:1b,NoGravity:1b,IsImmuneToZombification:1b,Inventory:%s%s}`, float64(-12+i%4*8)+.5, float64(6+i/4*7)+.5, i, p.items, flag), "commands.summon.success")
				check(i, "summon", p.hunt, p.want)
			}
			for i, p := range cases {
				sel := fmt.Sprintf("entity @e[tag=pg%d,limit=1]", i)
				c.command("data merge "+sel+` {CannotHunt:1b,Inventory:[{id:"minecraft:stone",count:13}]}`, "commands.data.entity.modified")
				check(i, "baseline", 1, plain)
				c.command(fmt.Sprintf("data "+p.edit, sel), "commands.data.entity.modified")
				check(i, "edit", p.afterHunt, p.after)
			}
		})
	}
}
