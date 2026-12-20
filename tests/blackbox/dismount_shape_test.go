//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestDismountShapeParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2"}, map[string]string{"ops.json": opsJSONFor("Walker")}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c, r, w, _ := joinPlayEid(t, target.addr, "Walker")
			defer c.Close()
			confirmLoadedBlackbox(t, c, r, w, 1)
			setupPlayerTickBarrierBB(t, w)
			sendCommand(t, w, "gamemode adventure @s")
			sink := newChatSinkTP(r, w)
			collect := func(tag string) []string {
				var lines []string
				waitPlayerTicksBB(t, w, func(m string) []string {
					l := waitForExactSayBB(t, sink, m, 6*time.Second)
					lines = append(lines, l...)
					return l
				}, tag, 4)
				return lines
			}
			// The first exit and the fallback are different for each vehicle.
			const fallback = 0
			for _, v := range []struct {
				kind      string
				x, z      float64
				alternate [3]float64
			}{
				{"pig", 7.5, .5, [3]float64{9.5, -60, .5}},
				{"minecart", 8.5, -.5, [3]float64{8.5, -60, 1.5}},
				{"oak_boat", 8.5, 1.7722768119620014, [3]float64{8.5, -59.4375, .5}},
			} {
				bx, bz := int(math.Floor(v.x)), int(math.Floor(v.z))
				for i, tc := range []struct {
					block   string
					y       int
					landing float64
				}{
					{"stone_slab[type=bottom]", -60, -59.5},
					{"stone_slab[type=top]", -60, fallback},
					{"soul_sand", -60, -59.125},
					{"honey_block", -60, -59.0625},
					{"snow[layers=4]", -60, -59.625},
					{"stone_slab[type=bottom]", -61, fallback},
					{"soul_sand", -61, fallback},
					{"oak_fence", -61, -59.5},
					{"oak_fence", -60, fallback},
					{"white_carpet", -60, -59.9375},
					{"stone", -60, fallback},
					{"air", -61, fallback},
				} {
					tag := fmt.Sprintf("SHAPE%s%d", v.kind, i)
					sendCommand(t, w, "tp @s 4.5 -60 0.5 0 0")
					sendCommand(t, w, fmt.Sprintf("setblock %d %d %d %s", bx, tc.y, bz, tc.block))
					sendCommand(t, w, fmt.Sprintf(`summon %s 8.5 -60 0.5 {Rotation:[0.0f,0.0f],Tags:["shape_ride"],NoAI:1b,NoGravity:1b}`, v.kind))
					sendCommand(t, w, "ride @s mount @e[tag=shape_ride,limit=1]")
					collect(tag + "M")
					sendCommand(t, w, "ride @s dismount")
					want := [3]float64{v.x, tc.landing, v.z}
					if tc.landing == fallback {
						want = v.alternate
					}
					checkRideSync(t, fmt.Sprintf("%s %s at %d", v.kind, tc.block, tc.y), collect(tag+"D"), want)
					sendCommand(t, w, "kill @e[tag=shape_ride]")
					sendCommand(t, w, fmt.Sprintf("setblock %d -60 %d air", bx, bz))
					sendCommand(t, w, fmt.Sprintf("setblock %d -61 %d stone", bx, bz))
				}
			}
		})
	}
}

func checkRideSync(t *testing.T, tag string, lines []string, want [3]float64) {
	t.Helper()
	var got [][3]float64
	for _, line := range lines {
		if body, ok := strings.CutPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySyncPos)); ok {
			x, y, z, valid := parseSyncPos([]byte(body))
			if !valid {
				t.Fatalf("%s malformed position packet", tag)
			}
			got = append(got, [3]float64{x, y, z})
		}
	}
	if len(got) != 1 || got[0] != want {
		t.Errorf("%s positions %v, want %v", tag, got, want)
	}
}
