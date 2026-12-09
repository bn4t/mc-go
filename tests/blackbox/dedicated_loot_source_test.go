//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedLootSourceParity(t *testing.T) {
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			control, stop := startDedicatedWorldRCON(t, jar, t.TempDir(), target, settings, nil)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -59 8", "Test passed")
			check("tick freeze", "The game is frozen")
			check("setworldspawn 8 -60 8", "Set the world spawn point to 8, -60, 8 [0.0, 0.0] in minecraft:overworld")
			check("setblock 6 -59 7 minecraft:stone", "Changed the block at 6, -59, 7")
			check("setblock 8 -59 8 minecraft:chest", "Changed the block at 8, -59, 8")
			check("setblock 12 -59 11 minecraft:chest", "Changed the block at 12, -59, 11")

			const cobble = "Dropped 1 [Cobblestone] from loot table minecraft:blocks/stone"
			const dirt = "Dropped 1 [Dirt]"
			const requiresEntity = "An entity is required to run this command here"
			check("loot insert ~ ~1 ~ mine ~-2 ~1 ~-1 minecraft:iron_pickaxe", cobble)
			check("data get block 8 -59 8 Items[0].id", `8, -59, 8 has the following block data: "minecraft:cobblestone"`)
			check("execute positioned 11.75 -58.75 11.25 run loot replace block ~.5 ~-.1 ~.5 container.0 mine ~-5.5 ~-.1 ~-4.1 minecraft:iron_pickaxe", cobble)
			check("data get block 12 -59 11 Items[0].id", `12, -59, 11 has the following block data: "minecraft:cobblestone"`)
			check("execute positioned 11.75 -58.75 11.25 run loot insert ~.5 ~-.1 ~.5 fish minecraft:blocks/dirt ~-.5 ~-.1 ~.5 minecraft:fishing_rod", dirt)
			check("data get block 12 -59 11 Items[1].id", `12, -59, 11 has the following block data: "minecraft:dirt"`)
			check("loot insert 8 -59 8 mine 6 -59 7", cobble)
			check("data get block 8 -59 8 Items[0].count", "8, -59, 8 has the following block data: 2")
			check("loot insert 8 -59 8 mine 6 -59 7 mainhand", requiresEntity)
			check("loot insert 8 -59 8 fish minecraft:blocks/dirt 6 -59 7 offhand", requiresEntity)

			for _, tc := range []struct{ input, want string }{
				{"3.25 -59.5 4.75", "[3.25d, -59.5d, 4.75d]"},
				{"3 -59 4", "[3.5d, -59.0d, 4.5d]"},
				{"~.25 ~1.25 ~-.75", "[8.25d, -58.75d, 7.25d]"},
				{"^.25 ^1.25 ^-.75", "[8.25d, -58.75d, 7.25d]"},
			} {
				check("loot spawn "+tc.input+" loot minecraft:blocks/dirt", dirt)
				check("data get entity @e[type=minecraft:item,limit=1] Pos", "Dirt has the following entity data: "+tc.want)
				check("kill @e[type=minecraft:item]", "Killed Dirt")
			}

			check("scoreboard objectives add drops dummy", "Created new objective [drops]")
			check("scoreboard players set result drops -99", "Set [drops] for result to -99")
			const store = "execute store result score result drops run "
			const get = "scoreboard players get result drops"
			check(store+"loot spawn 3 -59 4 loot minecraft:blocks/clay", "Dropped 4 [Clay Ball]")
			check("data get entity @e[type=minecraft:item,limit=1] PickupDelay", "Clay Ball has the following entity data: 10s")
			check(get, "result has 1 [drops]")
			check(store+"loot replace block 8 -59 8 container.1 2 loot minecraft:blocks/dirt", "Dropped 2 items")
			check(get, "result has 2 [drops]")
			check(store+"loot insert 6 -59 7 loot minecraft:blocks/dirt", "Target position 6, -59, 7 is not a container")
			check(get, "result has 0 [drops]")
			check("loot insert 8.0 -59 8 loot minecraft:blocks/dirt", "Invalid integer '8.0'...ot insert 8.0 -59 8 loot minecraft:blocks/dirt<--[HERE]")
			check("loot spawn 3 -59 4e0 loot minecraft:blocks/dirt", "Expected whitespace to end one argument, but found trailing data...wn 3 -59 4e0 loot minecraft:blocks/dirt<--[HERE]")
			check("loot spawn 3e0 -59 4 loot minecraft:blocks/dirt", "Incomplete (expected 3 coordinates)...oot spawn 3e0 -59 4 loot minecraft:blocks/dirt<--[HERE]")
			stop()
		})
	}
}
