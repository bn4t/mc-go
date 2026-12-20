//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSpearHandParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2"}, map[string]string{"ops.json": opsJSONFor("Walker", "Watcher")}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			w, eid, sink, peer := joinTrackedWalker(t, target.addr, "item replace entity @s weapon.mainhand with wooden_spear", "item replace entity @s weapon.offhand with iron_spear")
			check := func(mark string, want ...byte) {
				t.Helper()
				var lines []string
				waitPlayerTicksBB(t, w, func(m string) []string {
					l := waitForExactSayBB(t, sink, m, 6*time.Second)
					lines = append(lines, l...)
					return l
				}, mark, 6)
				sendCommand(t, w, "say "+mark)
				for i, ls := range [][]string{lines, waitForExactSayBB(t, peer, mark, 6*time.Second)} {
					var got []byte
					for _, line := range ls {
						if body, ok := strings.CutPrefix(line, fmt.Sprintf("%#x:", server.IDPlayEntityMetadata)); ok {
							id, n, err := protocol.ReadVarIntFromBytes([]byte(body))
							if err != nil {
								t.Fatal(err)
							}
							if id == eid && len(body) > n && body[n] == 8 {
								part := body[n:]
								if len(part) != 4 || part[1] != 0 || part[3] != 0xff {
									t.Fatalf("%s malformed hand metadata %x", mark, part)
								}
								got = append(got, part[2])
							}
						}
					}
					if !slices.Equal(got, want) {
						t.Errorf("%s viewer %d got hand flags %v want %v", mark, i, got, want)
					}
				}
			}
			check("READY")
			sendUseItem(t, w, 0, 1)
			check("MAIN", 1)
			sendUseItem(t, w, 0, 2)
			check("REPEAT")
			sendDig(t, w, 5, 0, 0, 0, 0)
			check("RELEASE", 0)
			sendUseItem(t, w, 1, 3)
			check("OFF", 3)
			sendHeldSwitch(w, 1)
			check("SWITCH")
			sendDig(t, w, 5, 0, 0, 0, 0)
			check("STOP", 2)
			sendHeldSwitch(w, 0)
			check("BACK")
			sendUseItem(t, w, 0, 4)
			check("AGAIN", 1)
			sendHeldSwitch(w, 1)
			check("DESELECT", 0)
			sendUseItem(t, w, 1, 5)
			check("OFFONLY", 3)
			sendCommand(t, w, "item replace entity @s weapon.offhand with stone")
			check("REPLACE", 2)

			// Identical stacks distinguish an explicit stop from the
			// ordinary held-item change detected on the next tick.
			sendHeldSwitch(w, 0)
			sendCommand(t, w, "item replace entity @s weapon.offhand with wooden_spear")
			check("MATCH")
			sendUseItem(t, w, 1, 6)
			check("MATCHOFF", 3)
			sendDig(t, w, 6, 0, 0, 0, 0)
			check("SWAP", 2)
		})
	}
}
