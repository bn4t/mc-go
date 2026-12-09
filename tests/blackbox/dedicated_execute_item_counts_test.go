//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedExecuteItemCountsParity(t *testing.T) {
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
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:diamond",count:2},{Slot:1b,id:"minecraft:diamond",count:4}]}`, "Changed the block at 7, -59, 7")

			const diamonds = "items block 7 -59 7 container.* minecraft:diamond"
			const stone = "items block 7 -59 7 container.* minecraft:stone"
			check("execute if "+diamonds, "Test passed. Count: 6")
			check("execute if items block 7 -59 7 container.1 minecraft:diamond", "Test passed. Count: 4")
			check("execute if items block 7 -59 7 container.2 minecraft:air", "Test failed")
			check("execute unless "+diamonds, "Test failed. Count: 6")
			check("execute unless "+stone, "Test passed")
			check("scoreboard objectives add counts dummy", "Created new objective [counts]")
			const store = "execute store result score result counts "
			const get = "scoreboard players get result counts"
			check(store+"if "+diamonds, "Test passed. Count: 6")
			check(get, "result has 6 [counts]")
			check(store+"unless "+diamonds, "Test failed. Count: 6")
			check(get, "result has 0 [counts]")
			check(store+"unless "+stone, "Test passed")
			check(get, "result has 1 [counts]")

			check("summon minecraft:armor_stand 8 -59 8", "Summoned new Armor Stand")
			const armorStand = "@e[type=armor_stand,limit=1]"
			check("item replace entity "+armorStand+" weapon.mainhand with minecraft:diamond 3", "Replaced a slot on Armor Stand with [Diamond]")
			check("item replace entity "+armorStand+" weapon.offhand with minecraft:diamond 2", "Replaced a slot on Armor Stand with [Diamond]")
			const hands = "items entity " + armorStand + " weapon.* minecraft:diamond"
			check("execute if "+hands, "Test passed. Count: 5")
			check("execute unless "+hands, "Test failed. Count: 5")
			stop()
		})
	}
}
