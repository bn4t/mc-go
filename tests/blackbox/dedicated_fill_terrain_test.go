//go:build blackbox

package blackbox

import (
	"net"
	"testing"
	"time"
)

const dedicatedCrossChunkFill = "fill 1064 302 1032 1096 302 1032 minecraft:glass"

func TestDedicatedFillTerrainLifetimeParity(t *testing.T) {
	const (
		unloaded = "That position is not loaded"
		left     = "execute if block 1064 302 1032 "
		right    = "execute if block 1096 302 1032 "
		gap      = "execute if block 1080 302 1032 "
		neighbor = "execute if block 1080 302 1048 minecraft:air"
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
			checkRCONIPv4Reply(t, control, 86, gap+"minecraft:air", unloaded)

			checkRCONIPv4ReplyWithin(t, control, 87, dedicatedCrossChunkFill+" replace minecraft:gold_block", "No blocks were filled", 40*time.Second)
			checkRCONIPv4Reply(t, control, 88, gap+"minecraft:air", "Test passed")
			checkRCONIPv4Reply(t, control, 89, "execute if loaded 1080 302 1032", "Test failed")
			checkRCONIPv4Reply(t, control, 90, neighbor, unloaded)
			checkRCONIPv4Reply(t, control, 91, "forceload query 1080 1032",
				"Chunk at [67, 64] in minecraft:overworld is not marked for force loading")

			gameTime := dedicatedPauseGameTime(t, control)
			start := gameTime()
			checkRCONIPv4Reply(t, control, 92, "tick step 1", "Stepping 1 tick(s)")
			waitDedicatedGameTime(t, gameTime, start+1)
			checkRCONIPv4Reply(t, control, 93, gap+"minecraft:air", "Test passed")
			checkRCONIPv4Reply(t, control, 94, "tick step 2", "Stepping 2 tick(s)")
			waitDedicatedGameTime(t, gameTime, start+3)
			checkRCONIPv4Reply(t, control, 95, gap+"minecraft:air", unloaded)

			checkRCONIPv4ReplyWithin(t, control, 96, "execute run "+dedicatedCrossChunkFill+" strict", "Successfully filled 33 block(s)", 40*time.Second)
			checkRCONIPv4Reply(t, control, 97, gap+"minecraft:glass", "Test passed")
			checkRCONIPv4Reply(t, control, 98, "setblock 1080 302 1032 minecraft:stone", "Changed the block at 1080, 302, 1032")
			checkRCONIPv4Reply(t, control, 99, gap+"minecraft:stone", "Test passed")
			checkRCONIPv4Reply(t, control, 100, "execute if loaded 1080 302 1032", "Test failed")
			checkRCONIPv4Reply(t, control, 101, neighbor, unloaded)
			checkRCONIPv4Reply(t, control, 102, "tick step 2", "Stepping 2 tick(s)")
			waitDedicatedGameTime(t, gameTime, start+5)
			checkRCONIPv4Reply(t, control, 103, gap+"minecraft:stone", unloaded)
			checkRCONIPv4Reply(t, control, 104, left+"minecraft:glass", "Test passed")
			checkRCONIPv4Reply(t, control, 105, right+"minecraft:glass", "Test passed")
			stop()
		})
	}
}

func TestDedicatedEmptyPausedFillTerrainParity(t *testing.T) {
	const gap = "execute if block 1080 302 1032 "
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "1"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			gameTime := dedicatedPauseGameTime(t, control)
			var paused int64
			deadline := time.Now().Add(15 * time.Second)
			for {
				paused = gameTime()
				time.Sleep(250 * time.Millisecond)
				if paused >= 19 && gameTime() == paused {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("empty server game time did not pause")
				}
			}
			checkRCONIPv4Reply(t, control, 81, "tick freeze", "The game is frozen")
			forceDedicatedCommandEndpoints(t, control)
			checkRCONIPv4Reply(t, control, 86, gap+"minecraft:air", "That position is not loaded")
			checkRCONIPv4ReplyWithin(t, control, 87, dedicatedCrossChunkFill+" strict", "Successfully filled 33 block(s)", 40*time.Second)
			checkRCONIPv4Reply(t, control, 88, gap+"minecraft:glass", "Test passed")
			checkRCONIPv4Reply(t, control, 89, "tick unfreeze", "The game is running normally")
			if got := gameTime(); got != paused {
				t.Fatalf("game time after unfreezing empty server = %d, want %d", got, paused)
			}
			checkRCONIPv4Reply(t, control, 90, gap+"minecraft:glass", "Test passed")
			checkRCONIPv4Reply(t, control, 91, "tick sprint 10", "The game is sprinting")
			waitForcedTerrainReply(t, control, 92, gap+"minecraft:glass", "That position is not loaded")
			if got := gameTime(); got <= paused {
				t.Fatalf("game time after sprint = %d, want more than %d", got, paused)
			}
			stop()
		})
	}
}

func forceDedicatedCommandEndpoints(t *testing.T, control net.Conn) {
	t.Helper()
	checkRCONIPv4ReplyWithin(t, control, 82, "forceload add 1032 1032",
		"Marked chunk [64, 64] in minecraft:overworld to be force loaded", 40*time.Second)
	checkRCONIPv4ReplyWithin(t, control, 83, "forceload add 1128 1032",
		"Marked chunk [70, 64] in minecraft:overworld to be force loaded", 40*time.Second)
	waitForcedTerrainReply(t, control, 84, "execute if block 1064 302 1032 minecraft:air", "Test passed")
	waitForcedTerrainReply(t, control, 85, "execute if block 1096 302 1032 minecraft:air", "Test passed")
}
