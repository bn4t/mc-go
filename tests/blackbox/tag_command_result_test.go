//go:build blackbox

package blackbox

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestTagCommandResultParity(t *testing.T) {
	const actor = "TagResult"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
			defer cancel()
			client := compactSaveOpen(t, ctx, target.addr, 776, actor)
			defer client.Close()
			d := movingBorderDriver{t: t, ctx: ctx, client: client}
			for _, fixture := range []string{
				`0 -60 0 {Tags:["zeta","alpha","mu","group"],CustomName:"First"}`,
				`1 -60 0 {Tags:["zeta","Beta","group"],CustomName:"Second"}`,
				`2 -60 0 {CustomName:"Empty"}`,
				`3 -60 0 {CustomName:"Blank"}`,
				"4 -60 0 {Tags:[\"😀\",\"\ue000\",\"zeta\",\"unicode\"],CustomName:\"Unicode\"}",
			} {
				movingBorderReply(t, d.command("summon minecraft:armor_stand "+fixture), "commands.summon.success")
			}
			movingBorderReply(t, d.command("scoreboard objectives add tag_results dummy"), "commands.scoreboard.objectives.add.success")
			plain := func(value any) string {
				if wrapped, ok := value.(map[string]any); ok && len(wrapped) == 1 {
					if inner, ok := wrapped[""]; ok {
						value = inner
					}
				}
				return componentPlain(value)
			}
			checkScore := func(holder string, want int) {
				t.Helper()
				args := movingBorderReply(t, d.command("scoreboard players get "+holder+" tag_results"), "commands.scoreboard.players.get.success")
				if len(args) != 3 || plain(args[1]) != strconv.Itoa(want) {
					t.Fatalf("stored %s = %v, want %d", holder, args, want)
				}
			}
			group := "@e[type=minecraft:armor_stand,tag=group]"
			for _, tc := range []struct {
				command, key string
				args         []string
				result       int
			}{
				{"tag @e[type=minecraft:armor_stand,name=First] list", "commands.tag.list.single.success", []string{"First", "4", "alpha, group, mu, zeta"}, 4},
				{"tag @e[type=minecraft:armor_stand,name=Unicode] list", "commands.tag.list.single.success", []string{"Unicode", "4", "unicode, zeta, 😀, \ue000"}, 4},
				{"tag @e[type=minecraft:armor_stand,name=Empty] list", "commands.tag.list.single.empty", []string{"Empty"}, 0},
				{"tag " + group + " list", "commands.tag.list.multiple.success", []string{"2", "5", "Beta, alpha, group, mu, zeta"}, 5},
				{"tag @e[type=minecraft:armor_stand,tag=!group,tag=!unicode] list", "commands.tag.list.multiple.empty", []string{"2"}, 0},
				{"tag " + group + " add mixed", "commands.tag.add.success.multiple", []string{"mixed", "2"}, 2},
				{"tag " + group + " add mixed", "commands.tag.add.failed", nil, 0},
				{"tag " + group + " remove mixed", "commands.tag.remove.success.multiple", []string{"mixed", "2"}, 2},
				{"tag " + group + " remove mixed", "commands.tag.remove.failed", nil, 0},
				{"tag @e[type=minecraft:armor_stand,name=Missing] list", "argument.entity.notfound.entity", nil, 0},
			} {
				movingBorderReply(t, d.command("scoreboard players set result tag_results -99"), "commands.scoreboard.players.set.success.single")
				args := movingBorderReply(t, d.command("execute store result score result tag_results run "+tc.command), tc.key)
				var values []string
				for _, value := range args {
					values = append(values, plain(value))
				}
				if !slices.Equal(values, tc.args) {
					t.Fatalf("%s args %q, want %q", tc.command, values, tc.args)
				}
				checkScore("result", tc.result)
			}
			movingBorderReply(t, d.command("execute store success score success tag_results run tag @e[type=minecraft:armor_stand,name=Empty] list"), "commands.tag.list.single.empty")
			checkScore("success", 1)
			movingBorderReply(t, d.command("execute store success score success tag_results run tag @e[type=minecraft:armor_stand,name=Missing] list"), "argument.entity.notfound.entity")
			checkScore("success", 0)
		})
	}
}
