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

func TestPlayerSoulSpeedParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2"}, map[string]string{"ops.json": opsJSONFor("Walker", "Watcher")}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			w, eid, sink, peer := joinTrackedWalker(t, target.addr, "setblock 3 -61 0 soul_soil", "setblock 4 -61 0 soul_soil")
			collect := func(mark string) [2][]string {
				t.Helper()
				var lines []string
				waitPlayerTicksBB(t, w, func(m string) []string {
					l := waitForExactSayBB(t, sink, m, 6*time.Second)
					lines = append(lines, l...)
					return l
				}, mark, 5)
				sendCommand(t, w, "say "+mark)
				return [2][]string{lines, waitForExactSayBB(t, peer, mark, 6*time.Second)}
			}
			packetsForWalker := func(ls []string) [][]spanAttr {
				t.Helper()
				var packets [][]spanAttr
				for _, line := range ls {
					body, ok := strings.CutPrefix(line, fmt.Sprintf("%#x:", server.IDPlayUpdateAttributes))
					if !ok {
						continue
					}
					id, attrs := parseSpanAttrs(t, []byte(body))
					if id == eid {
						packets = append(packets, attrs)
					}
				}
				return packets
			}
			check := func(mark string, want ...spanAttr) []string {
				t.Helper()
				lines := collect(mark)
				for i, ls := range lines {
					packets := packetsForWalker(ls)
					if len(packets) == 0 && len(want) == 0 {
						continue
					}
					if len(packets) != 1 || !slices.Equal(attrMultiset(packets[0]), attrMultiset(want)) {
						t.Errorf("%s viewer %d got %+v, want %+v", mark, i, packets, want)
					}
				}
				return lines[0]
			}
			equip := func(n int) {
				sendCommand(t, w, fmt.Sprintf("item replace entity @s armor.feet with diamond_boots[enchantments={soul_speed:%d}]", n))
			}
			equip(1)
			// Pairing can finish after the first chat marker. Wait for both
			// clients to see the boots before measuring movement updates.
			var ready [2]bool
			for attempt := 0; !ready[0] || !ready[1]; attempt++ {
				if attempt == 12 {
					t.Fatalf("missing initial boots attributes, ready %v", ready)
				}
				for i, ls := range collect(fmt.Sprintf("READY%d", attempt)) {
					for _, packet := range packetsForWalker(ls) {
						for _, attr := range packet {
							if attr.id == 1 && len(attr.mods) == 1 && attr.mods[0].key == "minecraft:armor.boots" {
								ready[i] = true
							}
						}
					}
				}
			}
			sendFallMove(t, w, 3.5, -60, true)
			check("SOIL", soulSpeedAttrs(0.04050000011920929, false)...)
			sendFallMove(t, w, 4.5, -60, true)
			check("NEXT")
			sendFallMove(t, w, 5.5, -59.5, false)
			check("AIR")
			sendFallMove(t, w, 5.5, -60, true)
			check("LAND")
			sendFallMove(t, w, 4.5, -60, true)
			check("BACK")
			equip(3)
			check("CHANGE", soulSpeedAttrs(0.06149999797344208, true)...)
			sendCommand(t, w, "item replace entity @s armor.feet with air")
			check("CLEAR", soulSpeedAttrs(0, true)...)
			equip(2)
			check("EQUIP", soulSpeedAttrs(0.050999999046325684, true)...)
			sendFallMove(t, w, 5.5, -60, true)
			check("OFF", soulSpeedAttrs(0, false)...)

			// Teleport while airborne, then land without crossing a cell.
			sendFallMove(t, w, 4.5, -60, true)
			check("RETURN", soulSpeedAttrs(0.050999999046325684, false)...)
			sendFallMove(t, w, 4.5, -59.5, false)
			check("JUMP")
			sendCommand(t, w, "tp @s 6.5 -60 0.5")
			check("TELEPORT")
			sendFallMove(t, w, 6.5, -60, true)
			check("STAND")
			sendFallMove(t, w, 7.5, -60, true)
			check("STEP", soulSpeedAttrs(0, false)...)
			checkSoulSpeedRides(t, w, check)
		})
	}
}

func soulSpeedAttrs(speed float64, armorChanged bool) []spanAttr {
	const key = "minecraft:enchantment.soul_speed/feet"
	attrs := []spanAttr{{id: 25}, {id: 26, base: 0.10000000149011612}}
	if speed != 0 {
		attrs[0].mods = []spanMod{{key: key, amount: 1}}
		attrs[1].mods = []spanMod{{key: key, amount: speed}}
	}
	if armorChanged {
		for i, amount := range []float64{3, 2} {
			attr := spanAttr{id: int32(i + 1)}
			if speed != 0 {
				attr.mods = []spanMod{{key: "minecraft:armor.boots", amount: amount}}
			}
			attrs = append(attrs, attr)
		}
	}
	return attrs
}

// Each ride starts and ends over soul soil. A seat in the same cell as
// the rider does not trigger a location update, even on mounting.
func checkSoulSpeedRides(t *testing.T, w *protocol.Writer, check func(string, ...spanAttr) []string) {
	t.Helper()
	sendCommand(t, w, "fill 9 -61 -3 18 -61 3 soul_soil")
	on := soulSpeedAttrs(.050999999046325684, false)
	off := soulSpeedAttrs(0, false)
	sendCommand(t, w, "tp @s 10.5 -60 0.5 0 0")
	check("FIELD", on...)
	for i, tc := range []struct {
		kind         string
		yaw, look    int
		startX, x, z float64
		blocked      bool
	}{
		{"pig", 0, 0, 10.5, 11.5, .5, false},
		{"oak_boat", 0, 0, 10.5, 12.5, 1.7722768119620014, false},
		{"minecart", 0, 0, 10.5, 12.5, -.5, false},
		{"pig", 90, 0, 10.5, 12.5, -.5, false},
		{"pig", 180, 0, 10.5, 13.5, .5, false},
		{"pig", 270, 0, 10.5, 12.5, 1.5, false},
		{"pig", 0, 0, 12.5, 11.5, .5, false},
		{"pig", 0, 0, 10.5, 13.5, .5, true},
		{"oak_boat", 0, 45, 10.5, 11.227723188037999, 1.7722768119620014, false},
	} {
		tag := fmt.Sprintf("RIDE%d", i)
		if tc.blocked {
			sendCommand(t, w, "setblock 11 -60 0 stone")
		}
		sendCommand(t, w, fmt.Sprintf("tp @s %g -60 0.5 %d 0", tc.startX, tc.look))
		sendCommand(t, w, fmt.Sprintf(`summon %s 12.5 -60 0.5 {Rotation:[%d.0f,0.0f],Tags:["ride_speed"],NoAI:1b,NoGravity:1b}`, tc.kind, tc.yaw))
		check(tag + "READY")
		mount, leave := off, on
		if tc.startX == 12.5 {
			mount, leave = nil, nil
		}
		seatY := -60.4125
		if tc.kind == "pig" {
			seatY = -59.73125002384186
		}
		sendCommand(t, w, "ride @s mount @e[tag=ride_speed,limit=1]")
		checkRideSync(t, tag+"MOUNT", check(tag+"MOUNT", mount...), [3]float64{12.5, seatY, .5})
		sendCommand(t, w, "ride @s dismount")
		checkRideSync(t, tag+"LEAVE", check(tag+"LEAVE", leave...), [3]float64{tc.x, -60, tc.z})
		sendCommand(t, w, "kill @e[tag=ride_speed]")
		if tc.blocked {
			sendCommand(t, w, "setblock 11 -60 0 air")
		}
		check(tag + "END")
	}
}
