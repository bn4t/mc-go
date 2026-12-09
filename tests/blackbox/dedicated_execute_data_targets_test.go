//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedExecuteDataTargetsParity(t *testing.T) {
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
			check("setblock 7 -59 7 minecraft:chest", "Changed the block at 7, -59, 7")
			check("setblock 7 -59 8 minecraft:stone", "Changed the block at 7, -59, 8")
			check("scoreboard objectives add fixture dummy", "Created new objective [fixture]")
			check("execute if data block 7 -59 7 Items", "Test passed. Count: 1")

			const stone = "data block 7 -59 8 Items"
			const notBlockEntity = "The target block is not a block entity"
			const missingEntity = "No entity was found"
			for _, tc := range []struct{ command, want string }{
				{"if " + stone, notBlockEntity},
				{"unless " + stone, notBlockEntity},
				{"if data block 8 330 8 Items", "That position is out of this world!"},
				{"unless data block 8000 -59 8000 Items", "That position is not loaded"},
				{"if data entity @e[type=armor_stand,limit=1] Health", missingEntity},
				{"if data entity @s Health", missingEntity},
				{"if data entity absentfixture Health", missingEntity},
				{"if data entity 01234567-89ab-cdef-0123-456789abcdef Health", missingEntity},
				{"if data storage parity:missing Items", "Test failed"},
				{"unless data storage parity:missing Items", "Test passed"},
				{"if " + stone + " if dimension minecraft:overworld", ""},
				{"unless " + stone + " positioned 7 -59 8 if dimension minecraft:overworld", ""},
				{"if dimension minecraft:the_nether if data entity @s Health", ""},
				{"if " + stone + " nope", "Incorrect argument for command...9 8 Items nope<--[HERE]"},
			} {
				check("execute "+tc.command, tc.want)
			}
			const witness = " run scoreboard players set witness fixture 5"
			check("execute if "+stone+witness, "")
			check("execute unless "+stone+witness, "")
			check("execute unless data entity absentfixture Health"+witness, "")
			check("scoreboard players get witness fixture", "Can't get value of fixture for witness; none is set")

			const setResult = "scoreboard players set result fixture 9"
			const getResult = "scoreboard players get result fixture"
			const storedNine = "Set [fixture] for result to 9"
			const storeResult = "execute store result score result fixture "
			check(setResult, storedNine)
			check(storeResult+"if "+stone, notBlockEntity)
			check(getResult, "result has 0 [fixture]")
			check(setResult, storedNine)
			check("execute store success score result fixture unless data entity @s Health", missingEntity)
			check(getResult, "result has 0 [fixture]")
			check(setResult, storedNine)
			check(storeResult+"unless "+stone+witness, "")
			check(getResult, "result has 9 [fixture]")
			check("scoreboard players get witness fixture", "Can't get value of fixture for witness; none is set")
			stop()
		})
	}
}
