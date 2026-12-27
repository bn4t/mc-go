//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// The gamerule root iterates a map. Check individual rules here and
// leave the sorted listing to the command level test.
func helpTopics() []string {
	var commands []string
	for _, root := range strings.Fields(`
 advancement attribute execute bossbar clear clone damage data datapack
debug defaultgamemode dialog difficulty effect me enchant experience xp
fill fillbiome forceload function gamemode give help item kick
kill list locate loot msg tell w swing particle
place playsound random reload recipe fetchprofile return ride rotate
say schedule scoreboard seed version setblock spawnpoint setworldspawn spectate
spreadplayers stopsound stopwatch summon tag team teammsg tm teleport
tp tellraw test tick time title trigger waypoint weather
worldborder jfr ban-ip banlist ban deop op pardon pardon-ip
perf save-all save-off save-on setidletimeout stop transfer whitelist
 `) {
		commands = append(commands, "help "+root)
	}
	return append(commands, []string{
		"help time ", "help time  ", "help time   ",
		"help time\t", "help time \t", "help time\t ",
		"help /time", "help Time", "help nope",
		"help time nope", "help time nope extra", "help time query",
		"help time query ", "help time query  ", "help time query time",
		"help time query day", "help time query day ", "help time query day repetition",
		"help time query gametime", "help time query unknown", "help time of",
		"help time of general", "help time of minecraft:overworld", "help time of minecraft:overworld query",
		"help time of xxx query", "help time set", "help time set night",
		"help time set 120", "help time add", "help time rate",
		"help weather clear", "help weather thunder", "help weather rain 1",
		"help weather snow", "help list uuids", "help help time",
		"help random value", "help random reset", "help random roll",
		"help random roll 2..8", "help execute run", "help execute run time",
		"help execute if", "help execute if data", "help execute as",
		"help execute as @s", "help execute as @s run", "help execute as @s run weather",
		"help scoreboard players", "help scoreboard objectives", "help data get",
		"help data get block", "help data get block 7 -59 7", "help tick step",
		"help tick", "help gamerule keep_inventory", "help gamerule advance_weather",
		"help setblock 7 -59 7", "help give @s", "help give @s apple",
		"help tell hello", "help msg @s", "help trigger abc",
		"help summon pig", "help effect give", "help bossbar set",
		"help team add", "help fill 7 -59 7 8 -59 8", "help unrecognized syntax",
		"execute run help time", "execute if loaded 7 -59 7 run help list", "execute if items block 7 -59 7 container.2 * run help list",
		"execute run help time  ", "help  time", "help   time",
		"help\t time",
	}...)
}

func moreHelpTopics() []string {
	return []string{
		"help ", "help  ", "help   ",
		"help /help", "help help ", "help time set day",
		"help execute if block", "help data get entity @s", "help execute as @s run time",
		"help time query foo", "help time query minecraft:day", "help list uuids ",
		"help weather  clear", "help time  query", "help random roll 1..6",
		"help random value 0", "help data get entity @s Health", "help execute run say test",
	}
}

func playerHelpTopics() []string {
	var inputs []string
	seen := map[string]bool{}
	for _, input := range helpTopics() {
		if !strings.Contains(input, "\t") && !seen[input] {
			inputs = append(inputs, input)
			seen[input] = true
		}
	}
	return append(inputs, moreHelpTopics()...)
}

// Check usage text, aliases and nested topics. A complete leaf can
// succeed with zero lines. Syntax failures leave both scores untouched.
func TestDedicatedHelpTopicsParity(t *testing.T) {
	var official []string
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			c, stop := startDedicatedWorldRCON(t, jar, t.TempDir(), target, map[string]string{"pause-when-empty-seconds": "0"}, nil)
			defer c.Close()
			defer stop()
			n := int32(1001)
			check := func(s, want string) { t.Helper(); n++; checkRCONIPv4ReplyWithin(t, c, n, s, want, 40*time.Second) }
			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, c, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check("setblock 7 -59 7 chest", "Changed the block at 7, -59, 7")

			commands := append(helpTopics(), "scoreboard objectives add Guide dummy")
			for _, topic := range []string{
				"time", "time query", "time query day", "time query gametime", "time foo",
				"execute", "execute if data", "execute if", "execute run", "execute as @s",
				"execute as @s run time", "random", "weather", "list", "help",
				"help time", "seed", "gamerule advance_weather", "xyz", "xp",
				"say", "give @s", "data get block 7 -59 7", "tick step", "/help",
				" time", "",
			} {
				commands = append(commands,
					"scoreboard players set Ok Guide -7",
					"scoreboard players set Count Guide -7",
					"execute store result score Count Guide store success score Ok Guide run help "+topic,
					"scoreboard players get Count Guide",
					"scoreboard players get Ok Guide",
				)
			}
			commands = append(commands, moreHelpTopics()...)
			commands = append(commands,
				"help  ", "help /time", "help\t", "help\t time",
				"help time\t", "help time \t", "help \t", "help /",
				"help  list",
			)
			if len(commands) != 328 {
				t.Fatalf("got %d commands", len(commands))
			}
			rows := make([]string, 0, len(commands))
			for i, cmd := range commands {
				n++
				reply := forcedTerrainRCON(t, c, n, cmd)
				row := fmt.Sprintf("%q => %q", cmd, reply)
				if official != nil && row != official[i] {
					t.Errorf("row %d got %s, want %s", i, row, official[i])
				}
				rows = append(rows, row)
			}
			checkHiveRows(t, "Help topics and scores", rows, "d61a349300b52e6acf4df11dc781bd4beeb8045fdac20f6d7f0f1ba1d30cc87f")
			official = rows
		})
	}
}
