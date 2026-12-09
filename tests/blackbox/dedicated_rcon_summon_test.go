//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestDedicatedRCONSummonParity(t *testing.T) {
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			if err := world.WriteLevel(world.LevelData{Dir: filepath.Join(dir, "world"), LevelName: "world", Generator: "flat", Spawn: [3]int{8, -60, 4}}); err != nil {
				t.Fatal(err)
			}
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -60 4", "Test passed")
			check("tick freeze", "The game is frozen")
			const summoned = "Summoned new Armor Stand"
			check("summon minecraft:armor_stand", summoned)
			check("data get entity @e[type=minecraft:armor_stand,limit=1] Pos", "Armor Stand has the following entity data: [8.0d, -60.0d, 4.0d]")

			for _, tc := range []struct{ command, tag, pose string }{
				{`summon minecraft:armor_stand ~2 ~ ~3 {Tags:["rel"]}`, "rel", "[10.0d, -60.0d, 7.0d]"},
				{`summon minecraft:armor_stand 0 -60 0 {Tags:["absolute"]}`, "absolute", "[0.5d, -60.0d, 0.5d]"},
				{`execute positioned 12.25 -59 1.75 run summon minecraft:armor_stand ~1 ~ ~-1 {Tags:["nested"]}`, "nested", "[13.25d, -59.0d, 0.75d]"},
				{`execute positioned 2 -60 2 rotated 0 0 run summon minecraft:armor_stand ^ ^ ^1 {Tags:["local"]}`, "local", "[2.5d, -60.0d, 3.5d]"},
				{`summon minecraft:armor_stand 0 400 0 {Tags:["high"]}`, "high", "[0.5d, 400.0d, 0.5d]"},
			} {
				check(tc.command, summoned)
				check("data get entity @e[tag="+tc.tag+",limit=1] Pos", "Armor Stand has the following entity data: "+tc.pose)
			}
			const invalid = "Invalid position for summon"
			for _, at := range []string{"30000000 -60 0", "-30000001 -60 0", "0 20000000 0", "0 -20000001 0"} {
				check(`summon minecraft:armor_stand `+at+` {Tags:["invalid"]}`, invalid)
			}
			for _, at := range []string{"-30000000.0 -60 0", "0 -20000000 0", "29999999.9 -60 0"} {
				check("summon minecraft:item "+at, "Summoned new Air")
			}
			check("execute if entity @e[tag=invalid]", "Test failed")
			check("scoreboard objectives add called dummy", "Created new objective [called]")
			check("execute store result score res called run summon minecraft:armor_stand 3 -60 2", summoned)
			check("scoreboard players get res called", "res has 1 [called]")
			check("execute store result score res called run summon minecraft:armor_stand 30000000 -60 0", invalid)
			check("scoreboard players get res called", "res has 0 [called]")
			stop()
		})
	}
}
