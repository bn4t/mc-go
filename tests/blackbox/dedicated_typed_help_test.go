//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Test both typed argument branches and ambiguous continuations. Each
// command requests usage only. No target resolution or execution should
// be necessary, even for positions outside loaded chunks.
func typedHelpCommands() []string {
	commands := []string{"scoreboard objectives add Advice dummy"}
	for _, suffix := range []string{
		"", " time", " gamerule",
		" setblock", " execute as @s", " nonsense",
		" tp", " data get block a b c", " help command",
		" give @s bad",
	} {
		commands = append(commands, "scoreboard players set lines Advice -9", "scoreboard players set ok Advice -9",
			"execute store result score lines Advice store success score ok Advice run help"+suffix,
			"scoreboard players get lines Advice", "scoreboard players get ok Advice")
	}
	seen := map[string]bool{}
	add := func(topic string) {
		if !seen[topic] {
			commands = append(commands, "help "+topic)
			seen[topic] = true
		}
	}
	for _, topic := range []string{
		"time", "list", "time query",
		"time query time", "tp @s", "xp add",
		"w @s", "tell @s", "tm hey",
		"tp @s ~ ~ ~", "tp @s ~ ~ ~ facing", "help list",
		"help", "worldborder", "gamerule advance_weather",
		"/time", "TIME", "advancement grant",
		"bossbar add foo:bar", "random value 5..2", "worldborder set 1.2",
		"worldborder set -1", "worldborder set 3x", "playsound minecraft:fire",
		"playsound minecraft:bad sound", "tellraw @a", "kill @f",
		"scoreboard players get @s", "scoreboard players list", "scoreboard players set a q",
		"execute if loaded 1 2 3", "execute if block 1 2 3", "execute if block 1 2 3 stone",
		"summon minecraft:missing", "setblock 1 2 3 minecraft:bad", "weather clear -1",
		"tick rate 0", "tick step -1", "damage @s -1",
		"damage @s hello", "give @s bad", "enchant @s bad",
		"gamemode @a", "enchant @s sharpness", "effect give @s foo",
		"damage @s 3 cactus", "summon zombie", "locate structure bad",
		"item replace entity @s bad", "data get storage foo x", "data get entity @x",
		"data get block x y z", "data get block 0 1 2 foo[]", "weather rain 10s",
		"time set foo", "time of blah query", "execute positioned x y z",
		"time query day foo", "time query minecraft:day foo", "teleport @s",
		"teleport @s facing", "teleport @s ^ ^", "teleport 0 0 0",
		"teleport @s 0 0 0", "execute store result score bob x", "fill ~ ~ ~ ~ ~ ~ air",
		"give @a[tag=nope] stone 3", "give all stone",
	} {
		add(topic)
	}
	for _, group := range []struct{ parents, args []string }{
		{[]string{
			"setblock", "data get block", "execute if block",
			"fill 1 2 3", "execute if loaded", "clone",
			"spawnpoint @s", "teleport @s", "particle campfire_cosy_smoke",
		}, []string{
			"1", "1 2", "1 2 3",
			"1 2 3 stone", "x y z", "0 ~ ^",
			"1.5 2 3", "~0.25 ~ ~", "^ ^ ^",
			"0 0 0x",
		}},
		{[]string{
			"give", "experience set", "data get entity",
			"execute as", "teleport", "gamemode creative",
			"damage", "enchant", "msg",
			"tag",
		}, []string{
			"@s", "@a", "@e",
			"@n", "@x", "@",
			"@a[", "bob", "@a[limit=1]",
		}},
		{[]string{
			"setblock 1 2 3", "fill 0 0 0 1 1 1", "execute if block 0 0 0",
			"give @s", "item replace entity @s weapon.mainhand with",
		}, []string{
			"stone", "foo", "stone[blah]",
			"stone[]", "red_bed[part=foot]", "#stone",
			"stone{a:0}", "stone{", "#logs",
			"diamond", "Stone",
		}},
	} {
		for _, parent := range group.parents {
			for _, arg := range group.args {
				add(parent + " " + arg)
			}
		}
	}
	return commands
}

func TestDedicatedTypedHelpParity(t *testing.T) {
	var official []string
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			c, stop := startDedicatedWorldRCON(t, jar, t.TempDir(), target, map[string]string{"pause-when-empty-seconds": "0"}, nil)
			defer c.Close()
			defer stop()
			commands := typedHelpCommands()
			if len(commands) != 347 {
				t.Fatalf("got %d requests", len(commands))
			}
			var rows []string
			for i, cmd := range commands {
				id := int32(1001 + i)
				text := forcedTerrainRCON(t, c, id, cmd)
				// Bare help and the full gamerule topic exceed a single RCON
				// frame on 26.2. Both replies use only ASCII.
				for size := len(text); size == 4096; {
					got, typ, more := rconPktWithin(t, c, 40*time.Second)
					if got != id || typ != 0 {
						t.Fatalf("RCON continuation for %q: got %d/%d", cmd, got, typ)
					}
					size = len(more)
					text += more
				}
				// Only the map iteration order of gamerules varies. Preserve
				// root order, the number of lines, duplicates and byte content.
				if strings.HasSuffix(cmd, " run help") {
					lines := strings.Split(text, "/")
					for k, line := range lines {
						if strings.HasPrefix(line, "gamerule (") {
							lines[k] = strings.TrimPrefix(normHelpLine("/"+line), "/")
						}
					}
					text = strings.Join(lines, "/")
				} else if strings.HasSuffix(cmd, " run help gamerule") {
					lines := strings.Split(text, "/")
					slices.Sort(lines)
					text = strings.Join(lines, "/")
				}
				row := fmt.Sprintf("%q => %q", cmd, text)
				if official != nil && row != official[i] {
					t.Errorf("row %d got %s, want %s", i, row, official[i])
				}
				rows = append(rows, row)
			}
			checkHiveRows(t, "Typed help", rows, "8fad7bd431df89864493bbe779cb8898848d8e5b731074b8867720c82e7affc1")
			official = rows
		})
	}
}
