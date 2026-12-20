//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Each jump starts at rest. Capture the full position sync sent to a second
// player, including the velocity components that are absent from relative moves.
func TestPlayerJumpImpulseParity(t *testing.T) {
	const (
		base     = .41999998688697815
		honey    = .20999999344348907
		slow     = .0800000011920929
		diagonal = .05656854236973139
	)
	type setup struct {
		halveTotal bool
		boost      bool
		soulSpeed  int
		efficiency float64
	}
	cases := []struct {
		name          string
		x, y, dx, dy  float64
		before, after float32
		sprint        bool
		setup         setup
		vx, vy, vz    float64
	}{
		{"Forward", 2.5, -60, 0, .5, 0, 0, true, setup{}, 0, base, .2},
		{"East", 2.5, -60, 0, .5, -90, -90, true, setup{}, .2, base, 0},
		{"Turn", 2.5, -60, 0, .5, 35, 120, true, setup{}, -.11470656394958496, base, .1638365149497986},
		{"NoSprint", 2.5, -60, 0, .5, 35, 35, false, setup{}, 0, base, 0},
		{"Slime", 6.5, -59, 0, .5, 0, 0, false, setup{}, 0, base, 0},
		{"Honey", 4.5, -59.0625, 0, .5, 0, 0, false, setup{}, 0, honey, 0},
		{"HoneySprint", 4.5, -59.0625, 0, .5, 45, 45, true, setup{}, -diagonal, honey, diagonal},
		{"LeavingHoney", 4.5, -59.0625, -1, .5, 0, 0, true, setup{}, 0, honey, .2},
		{"OverHoney", 3.5, -60, 1, 1.25, 0, 0, true, setup{}, 0, base, slow},
		{"Soul", 8.5, -59.125, 0, .5, 0, 0, true, setup{}, 0, base, slow},
		{"IntoSoul", 7.5, -60, 1, 1.25, 0, 0, true, setup{soulSpeed: 1}, 0, base, slow},
		{"SoilToHoney", 5.5, -59, -1, .5, 0, 0, true, setup{soulSpeed: 1}, 0, base, .2},
		{"SoulI", 8.5, -59.125, 0, .5, 0, 0, true, setup{soulSpeed: 1}, 0, base, .2},
		{"SoulIII", 8.5, -59.125, 0, .5, 0, 0, true, setup{soulSpeed: 3}, 0, base, .2},
		{"SoulScaled", 8.5, -59.125, 0, .5, 0, 0, true, setup{soulSpeed: 1, halveTotal: true}, 0, base, .14000000953674316},
		{"HoneyBoots", 4.5, -59.0625, 0, .5, 0, 0, true, setup{soulSpeed: 1}, 0, honey, slow},
		{"Half", 8.5, -59.125, 0, .5, 0, 0, true, setup{efficiency: .5}, 0, base, .14000000953674316},
		{"Full", 4.5, -59.0625, 0, .5, 0, 0, true, setup{efficiency: 1}, 0, honey, .2},
		{"West", 2.5, -60, 0, .5, 90, 90, true, setup{}, -.2, base, 2.4492937051703357e-17},
		{"HoneyBoost", 4.5, -59.0625, 0, .5, 0, 0, false, setup{boost: true}, 0, .4099999964237213, 0},
	}
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2"}, map[string]string{"ops.json": opsJSONFor("Walker", "Watcher")}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			w, eid, sink, peer := joinTrackedWalker(t, target.addr, "setblock 4 -60 0 honey_block", "setblock 6 -60 0 slime_block", "setblock 8 -60 0 soul_sand", "setblock 5 -60 0 soul_soil")
			wait := func(mark string) []string {
				t.Helper()
				waitPlayerTicksBB(t, w, func(m string) []string { return waitForExactSayBB(t, sink, m, 6*time.Second) }, mark, 5)
				sendCommand(t, w, "say "+mark)
				return waitForExactSayBB(t, peer, mark, 6*time.Second)
			}
			for _, tc := range cases {
				sendCommand(t, w, fmt.Sprintf("tp @s %g %g 0.5 %g 0", tc.x, tc.y, tc.before))
				sendCommand(t, w, fmt.Sprintf("attribute @s minecraft:movement_efficiency base set %g", tc.setup.efficiency))
				if tc.setup.soulSpeed > 0 {
					sendCommand(t, w, fmt.Sprintf("item replace entity @s armor.feet with diamond_boots[enchantments={soul_speed:%d}]", tc.setup.soulSpeed))
				}
				if tc.setup.halveTotal {
					sendCommand(t, w, "attribute @s movement_efficiency modifier add test:scale -0.5 add_multiplied_total")
				}
				if tc.setup.boost {
					sendCommand(t, w, "effect give @s jump_boost infinite 1")
				} else {
					sendCommand(t, w, "effect clear @s jump_boost")
				}
				wait("TP" + tc.name)
				sendTrackedPose(t, w, tc.x, tc.y, .5, tc.before, 0, true)
				wait("STAND" + tc.name)
				if tc.sprint {
					sendPlayerCommand(w, 1, 0)
				} else {
					sendPlayerCommand(w, 2, 0)
				}
				x, y := tc.x+tc.dx, tc.y+tc.dy
				sendTrackedPose(t, w, x, y, .5, tc.after, 0, false)
				lines := wait("AIR" + tc.name)
				if tc.setup.halveTotal {
					sendCommand(t, w, "attribute @s movement_efficiency modifier remove test:scale")
				}
				// An active Soul Speed effect can survive an airborne teleport.
				// Unequip between trials so each jump starts independently.
				if tc.setup.soulSpeed > 0 {
					sendCommand(t, w, "item replace entity @s armor.feet with air")
					wait("RESET" + tc.name)
				}
				var want protocol.Buffer
				want.VarInt(eid)
				for _, v := range []float64{x, y, .5, tc.vx, tc.vy, tc.vz} {
					want.Double(v)
				}
				want.Float(tc.after)
				want.Float(0)
				want.Bool(false)
				count := 0
				for _, line := range lines {
					body, ok := strings.CutPrefix(line, fmt.Sprintf("%#x:", server.IDPlayEntityTeleportCB))
					if !ok {
						continue
					}
					id, _, err := protocol.ReadVarIntFromBytes([]byte(body))
					if err != nil {
						t.Fatal(err)
					}
					if id != eid {
						continue
					}
					count++
					if !bytes.Equal([]byte(body), want.Bytes()) {
						t.Errorf("%s sync %x, want %x", tc.name, body, want.Bytes())
					}
				}
				if count != 1 {
					t.Errorf("%s got %d jump sync packets, want 1", tc.name, count)
				}
			}
		})
	}
}
