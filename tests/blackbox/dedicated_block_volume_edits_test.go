//go:build blackbox

package blackbox

import (
	"testing"
	"time"
)

func TestDedicatedBlockVolumeEditAdmissionParity(t *testing.T) {
	const (
		unloaded = "That position is not loaded"
		source   = "clone 1064 302 1032 1096 302 1032 "
		clone    = source + "1000 303 1032 replace move"
		fill     = "fillbiome 1064 296 1028 1096 307 1039 minecraft:desert"
		biome    = "execute if biome 1070 301 1033 minecraft:desert"
		gap      = "execute if block 1080 297 1033 minecraft:air"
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
			waitForcedTerrainReply(t, control, 86, "execute if block 1000 303 1032 minecraft:air", "Test passed")
			waitForcedTerrainReply(t, control, 87, "execute if block 1024 303 1032 minecraft:air", "Test passed")
			request := int32(88)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 30*time.Second)
				request++
			}
			check("setblock 1064 302 1032 minecraft:glass", "Changed the block at 1064, 302, 1032")
			check("setblock 1024 303 1032 minecraft:stone", "Changed the block at 1024, 303, 1032")
			check(gap, unloaded)
			check(source+"1064 302 1032", "The source and destination areas cannot overlap")
			check("gamerule max_block_modifications 2", "Gamerule max_block_modifications is now set to: 2")
			check("clone 1064 302 1032 1071 302 1032 1065 302 1032", "The source and destination areas cannot overlap")
			check("clone 1064 302 1032 1071 302 1032 1071 304 1032",
				"Too many blocks in the specified area (maximum 2, but specified 8)")
			check(clone, "Too many blocks in the specified area (maximum 2, but specified 33)")
			check(fill, "Too many blocks in the specified volume (maximum 2, but specified 2673)")
			check("fillbiome 1064 296 1028 1080 307 1039 minecraft:desert", unloaded)
			check("clone 1064 322 1032 1064 322 1032 1096 302 1032", "That position is out of this world!")
			check("fillbiome 1064 322 1032 1064 322 1032 minecraft:desert", "That position is out of this world!")
			check("gamerule max_block_modifications 32768", "Gamerule max_block_modifications is now set to: 32768")

			check(clone, unloaded)
			check("clone 1024 303 1032 1056 303 1032 1064 304 1032", unloaded)
			check("execute if block 1000 303 1032 minecraft:air", "Test passed")
			check("execute if block 1064 304 1032 minecraft:air", "Test passed")
			check("execute if block 1064 302 1032 minecraft:glass", "Test passed")
			check(biome, "Test failed")
			check(fill, unloaded)
			check(biome, "Test failed")
			check(gap, unloaded)

			check("execute if blocks 1064 296 1028 1096 297 1039 1064 298 1028 masked", "Test passed. Count: 0")
			check(gap, "Test passed")
			check(clone, "Successfully cloned 33 block(s)")
			check("execute if block 1000 303 1032 minecraft:glass", "Test passed")
			check("execute if block 1064 302 1032 minecraft:air", "Test passed")
			check(fill, "81 biome entry/entries set between 1064, 296, 1028 and 1096, 304, 1036")
			check(biome, "Test passed")
			check("execute if biome 1081 301 1033 minecraft:desert", "Test passed")
			stop()
		})
	}
}
