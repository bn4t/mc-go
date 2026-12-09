//go:build blackbox

package blackbox

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestDedicatedRCONSpawnpointParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			props["gamemode"] = "survival"
			props["pause-when-empty-seconds"] = "0"
			var addr string
			var wait func() int
			if target == "vanilla" {
				addr, _, wait = vanillaConsole(t, jar, port, props, nil, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, nil)
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
			}
			control := dedicatedConsoleRCON(t, rconPort)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			check("setworldspawn 8 -60 4 19 25", "Set the world spawn point to 8, -60, 4 [19.0, 25.0] in minecraft:overworld")
			const requiresPlayer = "A player is required to run this command here"
			check("spawnpoint", requiresPlayer)
			openChatTestPeer(t, addr, "SpawnOne")
			openChatTestPeer(t, addr, "SpawnTwo")

			const set = "Set spawn point to "
			const one = " in minecraft:overworld for SpawnOne"
			const both = " in minecraft:overworld for 2 players"
			check("spawnpoint SpawnOne", set+"8, -60, 4 [0.0, 0.0]"+one)
			check("spawnpoint spawnone 8 -60 4", set+"8, -60, 4 [0.0, 0.0]"+one)
			check("spawnpoint @n[type=player,name=SpawnOne] 8 -60 4", set+"8, -60, 4 [0.0, 0.0]"+one)
			for _, selector := range []string{"@e[type=minecraft:player]", "@e[gamemode=survival]", "@e[level=..9]", "@e[advancements={minecraft:story/mine_stone=false}]"} {
				check("spawnpoint "+selector+" 8 -60 4", set+"8, -60, 4 [0.0, 0.0]"+both)
			}
			const playersOnly = "Only players may be affected by this command, but the provided selector includes entities"
			for _, argument := range []string{"@e", "@n", "@e[advancements={}]", server.DashUUID(server.OfflineUUID("SpawnOne"))} {
				line := "spawnpoint " + argument + " 8 -60 4"
				check(line, playersOnly+line+"<--[HERE]")
			}
			check("spawnpoint SpawnOne ~2 ~ ~-3 ~ ~", set+"10, -60, 1 [0.0, 0.0]"+one)
			check("execute positioned 12.75 -59.25 -1.25 rotated 10 -5 run spawnpoint SpawnOne ~.5 ~-.8 ~-.8 ~.5 ~-.5",
				set+"13, -61, -3 [10.5, -5.5]"+one)
			check("execute run rotate SpawnOne ~.5 ~-.5", "Rotated SpawnOne")
			check("execute run rotate SpawnOne 3e1 25", "Incomplete (expected 2 coordinates)... SpawnOne 3e1 25<--[HERE]")
			check("execute run rotate SpawnOne 30 2e1", "Expected whitespace to end one argument, but found trailing data...wnOne 30 2e1<--[HERE]")
			check("execute in minecraft:the_nether positioned 12.75 135.75 1.25 rotated 35 -10 run spawnpoint SpawnOne ~-3 ~2 ~2 ~10 ~5",
				set+"9, 137, 3 [45.0, -5.0] in minecraft:the_nether for SpawnOne")
			check("data get entity SpawnOne respawn", `SpawnOne has the following entity data: {pos: [I; 9, 137, 3], forced: 1b, pitch: -5.0f, dimension: "minecraft:the_nether", yaw: 45.0f}`)
			check("execute positioned 7.9 -60 3.25 rotated 90 30 as SpawnOne run spawnpoint", set+"7, -60, 3 [0.0, 0.0]"+one)
			check("execute positioned 8 -60 8 rotated 90 0 run spawnpoint @a ^ ^ ^4 ~ ~", set+"4, -60, 8 [90.0, 0.0]"+both)
			check("scoreboard objectives add point_probe dummy", "Created new objective [point_probe]")
			check("scoreboard players set result point_probe -99", "Set [point_probe] for result to -99")
			check("execute store result score result point_probe run spawnpoint @a 12 -60 20 50 -25", set+"12, -60, 20 [50.0, -25.0]"+both)
			check("scoreboard players get result point_probe", "result has 2 [point_probe]")
			check("execute store result score result point_probe run spawnpoint @a[name=Missing] 12 -60 20 50 -25", "No player was found")
			check("scoreboard players get result point_probe", "result has 0 [point_probe]")
			check("scoreboard players set result point_probe -99", "Set [point_probe] for result to -99")
			check("execute store result score result point_probe run spawnpoint", requiresPlayer)
			check("scoreboard players get result point_probe", "result has 0 [point_probe]")

			const two = " in minecraft:overworld for SpawnTwo"
			check("spawnpoint SpawnTwo -30000000 -20000000 -30000000 -181 200", set+"-30000000, -20000000, -30000000 [179.0, 90.0]"+two)
			check("spawnpoint SpawnTwo 29999999 19999999 29999999 181 -200", set+"29999999, 19999999, 29999999 [-179.0, -90.0]"+two)
			const outOfBounds = "That position is outside the allowed boundaries."
			for _, coords := range []string{"30000000 0 0", "0 -20000001 0", "-30000001 0 0", "0 0 30000000"} {
				check("spawnpoint SpawnTwo "+coords, outOfBounds)
			}
			check("scoreboard players set result point_probe -99", "Set [point_probe] for result to -99")
			check("execute store result score result point_probe run spawnpoint SpawnTwo 0 20000000 0", outOfBounds)
			check("scoreboard players get result point_probe", "result has 0 [point_probe]")

			check("save-all flush", "Saving the game (this may take a moment!)Saved the game")
			wants := map[string]map[string]any{
				"SpawnOne": {"dimension": "minecraft:overworld", "pos": []int32{12, -60, 20}, "yaw": float32(50), "pitch": float32(-25), "forced": int8(1)},
				"SpawnTwo": {"dimension": "minecraft:overworld", "pos": []int32{29999999, 19999999, 29999999}, "yaw": float32(-179), "pitch": float32(-90), "forced": int8(1)},
			}
			for player, want := range wants {
				if got := readPlayerSaveNBT(t, filepath.Join(dir, "world"), player)["respawn"]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s saved respawn = %#v, want %#v", player, got, want)
				}
			}
			check("stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
		})
	}
}
