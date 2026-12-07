//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestExecuteEntityConditionFeedbackParity(t *testing.T) {
	const name = "EntityCondition"
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, name)
			defer client.Close()
			movingBorderReply(t, capturePlayCommand(t, client, "tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, capturePlayCommand(t, client, "tp @s 8.5 -55 8.5"), "commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, client, "scoreboard objectives add entityCond dummy"), "commands.scoreboard.objectives.add.success")
			for _, x := range []float64{9.5, 10.5} {
				command := fmt.Sprintf(`summon minecraft:armor_stand %g -55 8.5 {Tags:["EntityCondPair"],Marker:1b,NoGravity:1b}`, x)
				movingBorderReply(t, capturePlayCommand(t, client, command), "commands.summon.success")
			}
			for _, path := range []struct{ name, prefix string }{{"plan", ""}, {"facing", "facing 12 -55 9 "}} {
				for _, tc := range []struct {
					name, condition, key   string
					count, result, success int32
				}{
					{"if_empty", "if entity @e[tag=EntityCondMissing]", "fail", 0, 0, 0},
					{"if_one", "if entity @s", "pass_count", 1, 1, 1},
					{"if_two", "if entity @e[tag=EntityCondPair]", "pass_count", 2, 2, 1},
					{"unless_empty", "unless entity @e[tag=EntityCondMissing]", "pass", 0, 1, 1},
					{"unless_one", "unless entity @s", "fail_count", 1, 0, 0},
					{"unless_two", "unless entity @e[tag=EntityCondPair]", "fail_count", 2, 0, 0},
				} {
					t.Run(path.name+"/"+tc.name, func(t *testing.T) {
						command := "execute " + path.prefix + tc.condition
						packets := capturePlayCommand(t, client, command)
						args := movingBorderReply(t, packets, "commands.execute.conditional."+tc.key)
						if tc.count == 0 && len(args) != 0 ||
							tc.count != 0 && (len(args) != 1 || unwrapComponentArgument(args[0]) != tc.count) {
							t.Errorf("%s receipt %s %v, want count %d", command, tc.key, args, tc.count)
						}
						t.Logf("%s feedback %s %v", command, tc.key, args)

						for _, holder := range []string{"result", "success"} {
							movingBorderReply(t, capturePlayCommand(t, client, "scoreboard players set "+holder+" entityCond 99"),
								"commands.scoreboard.players.set.success.single")
						}
						capturePlayCommand(t, client, "execute store result score result entityCond store success score success entityCond "+path.prefix+tc.condition)
						driver := movingBorderDriver{t: t, ctx: ctx, client: client}
						result := readEndReturnInteger(t, &driver, "scoreboard players get result entityCond", "commands.scoreboard.players.get.success")
						success := readEndReturnInteger(t, &driver, "scoreboard players get success entityCond", "commands.scoreboard.players.get.success")
						if result != tc.result || success != tc.success {
							t.Errorf("%s stored result=%d success=%d, want %d/%d", command, result, success, tc.result, tc.success)
						}
						t.Logf("stored result=%d success=%d", result, success)
					})
				}
			}
		})
	}
}
