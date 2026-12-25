//go:build blackbox

package blackbox

import (
	"testing"
)

func TestInventoryCommandResultsParity(t *testing.T) {
	names := []string{"InvResultV", "InvResultM"}
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(names...)}, nil)
	defer tg.cleanup()
	run := func(addr, name string) {
		d := &combatClock{t: t, peer: openChatTestPeer(t, addr, name)}
		command := func(c string) { d.command(c, "") }
		command("scoreboard objectives add native_result dummy")
		command("scoreboard objectives add native_success dummy")
		command("give @s minecraft:stone 8")
		command("recipe take @s minecraft:oak_boat")
		cases := []struct {
			command         string
			result, success int
		}{
			{"clear @s minecraft:stone 0", 8, 1},
			{"clear @s minecraft:stone 3", 3, 1},
			{"clear @s minecraft:stone 0", 5, 1},
			{"clear @s minecraft:diamond 0", 0, 0},
			{"clear @s minecraft:stone", 5, 1},
			{"clear @s minecraft:stone", 0, 0},
			{"recipe give @s minecraft:oak_boat", 1, 1},
			{"recipe give @s minecraft:oak_boat", 0, 0},
			{"recipe take @s minecraft:oak_boat", 1, 1},
			{"recipe take @s minecraft:oak_boat", 0, 0},
		}
		for i, c := range cases {
			command("scoreboard players set @s native_result -1")
			command("scoreboard players set @s native_success -1")
			command("execute store result score @s native_result store success score @s native_success run " + c.command)
			for _, probe := range []struct {
				objective string
				want      int
			}{{"native_result", c.result}, {"native_success", c.success}} {
				// Read the stored values themselves. A quiet container stream
				// does not establish that a scoreboard command has run.
				if got := d.playerScore(probe.objective); got != int64(probe.want) {
					t.Errorf("%s case %d %q: %s got %d want %d", name, i, c.command, probe.objective, got, probe.want)
				}
			}
		}
	}
	run(tg.vanilla, names[0])
	run(tg.mcgo, names[1])
}
