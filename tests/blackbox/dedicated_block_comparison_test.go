//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedBlockComparisonParity(t *testing.T) {
	const (
		gap      = "execute if block 1080 302 1032 minecraft:air"
		unloaded = "That position is not loaded"
		matched  = "blocks 1064 302 1032 1065 302 1032 1096 302 1032 "
		spanning = "blocks 1064 302 1032 1096 302 1032 1064 303 1032 "
	)
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			checkRCONIPv4Reply(t, control, 81, "tick freeze", "The game is frozen")
			forceDedicatedCommandEndpoints(t, control)
			request := int32(86)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 30*time.Second)
				request++
			}
			check(gap, unloaded)
			check("execute if "+matched+"all", "Test passed. Count: 2")
			check("execute unless "+matched+"all", "Test failed. Count: 2")
			check("execute if "+matched+"masked", "Test passed. Count: 0")
			check("execute unless "+matched+"masked", "Test failed. Count: 0")
			check("scoreboard objectives add compared dummy", "Created new objective [compared]")
			check("execute store result score matched compared if "+matched+"all", "Test passed. Count: 2")
			check("scoreboard players get matched compared", "matched has 2 [compared]")
			check("execute store result score masked compared if "+matched+"masked", "Test passed. Count: 0")
			check("scoreboard players get masked compared", "masked has 0 [compared]")
			check("execute store success score masked compared if "+matched+"masked", "Test passed. Count: 0")
			check("scoreboard players get masked compared", "masked has 1 [compared]")
			const cold = "blocks 1064 302 1032 1065 302 1032 1080 302 1032 all"
			check("execute if "+cold, unloaded)
			check("execute unless "+cold, unloaded)
			check("execute unless "+cold+" run scoreboard players set masked compared 99", "")
			check("scoreboard players get masked compared", "masked has 1 [compared]")
			check("execute if blocks 1064 322 1032 1064 322 1032 1096 302 1032 all", "That position is out of this world!")
			check("execute if blocks 1064 302 1032 1064 304 1032 1096 319 1032 all", "Test failed")
			check("execute if blocks 1064 -64 1032 1096 318 1035 1064 302 1032 all",
				"Too many blocks in the specified area (maximum 32768, but specified 50556)")

			check("setblock 1064 303 1032 minecraft:stone", "Changed the block at 1064, 303, 1032")
			check("execute if "+spanning+"all", "Test failed")
			check(gap, unloaded)
			check("execute if "+spanning+"masked", "Test passed. Count: 0")
			check(gap, "Test passed")
			check("execute if loaded 1080 302 1032", "Test failed")
			gameTime := dedicatedPauseGameTime(t, control)
			age := gameTime()
			check("tick step 1", "Stepping 1 tick(s)")
			waitDedicatedGameTime(t, gameTime, age+1)
			check(gap, "Test passed")
			check("tick step 2", "Stepping 2 tick(s)")
			waitDedicatedGameTime(t, gameTime, age+3)
			check(gap, unloaded)

			check("setblock 1064 302 1032 minecraft:chest", "Changed the block at 1064, 302, 1032")
			check("setblock 1096 302 1032 minecraft:chest", "Changed the block at 1096, 302, 1032")
			const chests = "execute if blocks 1064 302 1032 1064 302 1032 1096 302 1032 all"
			check(chests, "Test passed. Count: 1")
			check("item replace block 1064 302 1032 container.0 with minecraft:dirt", "Replaced a slot at 1064, 302, 1032 with [Dirt]")
			check(chests, "Test failed")
			stop()
		})
	}
}
