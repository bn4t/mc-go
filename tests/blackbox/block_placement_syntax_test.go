//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
	"time"
)

// Keep the trailing spaces. A blank after a complete position may
// start an empty block identifier instead of finishing the argument.
func blockPlacementInputs(inactive string, includeBare bool) []string {
	base := []string{
		"setblock 1 2 3 diamond",
		"setblock 0 9999 0 stone",
		"setblock 1 65",
		"setblock",
		"setblock ",
		"setblock 1",
		"setblock 1 2",
		"setblock 1 2 3",
		"setblock 1 2 3 ",
		"setblock 1 2 3  ",
		"setblock 1 2 3 minecraft:diamond",
		"setblock 1 2 3 unknown:other",
		"setblock 1 2 3 diamond[invalid=1]",
		"setblock 1 2 3 diamond{}",
		"setblock 1 2 3 DIAMOND",
		"setblock 1 2 3 diamond!",
		"setblock 1 2 3 minecraft:",
		"setblock 1 2 3 wrong ",
		"setblock 1 2 3 bad replace",
		"setblock 1 2 3 stone invalid",
		"setblock 1 2 3 stone invalid  ",
		"setblock 1 2 3 stone replace invalid",
		"setblock 1 2 3 stone replace ",
		"setblock 1 2 3 #stone",
		"setblock 1 -65 3 stone",
		"setblock 1 320 3 stone",
		"setblock 1 10000 3 diamond",
		"setblock 1000000 -59 3 stone",
		"setblock 29999999 -59 3 stone",
		"setblock 30000001 -59 3 stone",
		"setblock 30000001 10000 3 stone",
		"setblock x 2 3 stone",
		"setblock 1 z 3 stone",
		"setblock 1 2 q stone",
		"setblock 1.25 -59 3 stone",
		"setblock ~1.25 -59 ~ stone",
		"setblock ~ ~ ~x stone",
		"setblock ^ ^ 3 stone",
		"setblock ~ ^ ~ stone",
		"setblock 1 2 3 stone[foo=bar]",
		"setblock 1 2 3 red_bed[part=bad]",
		"setblock 1 2 3 stone[",
		"setblock 1 2 3 red_bed[part",
		"setblock 1 2 3 oak_log[axis=]",
		"setblock 1 2 3 oak_log[axis=y,axis=z]",
		"setblock 1 2 3 stone{}x",
		"execute if block 1 2 3 diamond",
		"execute if block 1 2 3 stone[no=bad]",
		"execute if block 1 2 3 red_bed[part=bad]",
		"execute if block 1 2 3 minecraft:diamond",
	}
	rows := append([]string(nil), base...)
	for _, cmd := range base {
		if !includeBare && cmd == "setblock" {
			continue
		}
		rows = append(rows, inactive+cmd)
	}
	for _, cmd := range base[:25] {
		rows = append(rows, "execute run "+cmd)
	}
	return rows
}

func TestBlockPlacementSyntaxParity(t *testing.T) {
	checkPlayerCommandRows(t, "", 124, "292b0880ef56cc7baa9c45fa7f1296dd42f8ba35388480effb4221fee2da53f5", func(d *combatClock) []string {
		return blockPlacementInputs("execute if items entity @s weapon.mainhand diamond run ", false)
	})
}

func TestDedicatedBlockPlacementSyntaxParity(t *testing.T) {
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
			check("setblock 7 -59 7 minecraft:chest", "Changed the block at 7, -59, 7")
			age := dedicatedPauseGameTime(t, c)
			before := age()
			var rows []string
			for _, cmd := range blockPlacementInputs("execute if items block 7 -59 7 container.2 * run ", true) {
				n++
				reply := forcedTerrainRCON(t, c, n, cmd)
				row := fmt.Sprintf("%q => %q", cmd, reply)
				if official != nil && row != official[len(rows)] {
					t.Errorf("row %d got %s, want %s", len(rows), row, official[len(rows)])
				}
				rows = append(rows, row)
			}
			if got := age(); got != before {
				t.Fatalf("commands moved frozen world age from %d to %d", before, got)
			}
			if len(rows) != 125 {
				t.Fatalf("expected 125 replies, got %d", len(rows))
			}
			checkHiveRows(t, "Block placement syntax", rows, "a47fe713b79338c0a198b3994eceadc51f0ba4f7bef3d27eb807d18616a8f6c0")
			official = rows
		})
	}
}
