//go:build blackbox

package blackbox

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The owner confirms teleports without echoing movement. Read the command
// receipt and the tracked player's play_time on the same observer stream.
func TestCommandTeleportTrackerParity(t *testing.T) {
	const op = "WatchTeleport"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(op)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			oc, opr, opw, _ := joinPlayEid(t, host.addr, op)
			defer oc.Close()
			awaitPlayReadyBlackbox(t, host.addr, oc, opr, opw)
			sink := newFtCadenceSink(opr, opw)
			serial := 0
			run := func(cmd, key string) []string {
				t.Helper()
				serial++
				marker := fmt.Sprintf("TRACKED_TP_%d_OK", serial)
				sendCommand(t, opw, cmd)
				sendCommand(t, opw, "say "+marker)
				lines := ftWaitSay(t, sink, marker)
				for _, line := range lines {
					if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySystemChatCB)) {
						if got, _, ok := componentArgs(line); ok && got == key {
							return lines
						}
					}
				}
				t.Fatalf("missing %s for %q", key, cmd)
				return nil
			}
			const success = "commands.teleport.success.location.single"
			run("tp @s 0.5 162 -4.5", success)
			run("scoreboard objectives add "+stationaryTime+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			run("scoreboard objectives setdisplay sidebar "+stationaryTime, "commands.scoreboard.objectives.display.set")
			run("tick freeze", "commands.tick.status.frozen")
			run("fill 1 161 0 6 161 0 stone", "commands.fill.success")
			// A burst of completed frames during terrain preparation can consume
			// the four-frame ingress window before the observer sees its target.
			// Keep the same bracket and phase checks on a slower player clock.
			run("tick rate 3", "commands.tick.rate.success")

			wc, wpr, wpw, id := joinPlayEid(t, host.addr, stationaryPlayer)
			defer wc.Close()
			awaitPlayReadyBlackbox(t, host.addr, wc, wpr, wpw)
			newFtCadenceSink(wpr, wpw)
			ids := server.LatestVersion().IDs
			capture := stationaryPlayerFrames{id: id}
			capture.read(t, sink.take())
			capture.wait(t, sink, capture.frame+8)
			if len(capture.body) < 2 || capture.body[0].packet != ids.PlaySpawnEntity || capture.body[1].packet != ids.PlayMoveEntityPos {
				t.Fatalf("missing initial player pairing: %+v", capture.body)
			}
			pair := capture.body[1].previous
			type event struct {
				score, packet int32
				data          string
			}
			var phases [2]bool
			step := func(dst string, parity int32, first int32, body string, air bool) {
				t.Helper()
				// Keep the whole observation off the independent 60-frame refresh.
				target := capture.frame + 1
				if (target-pair)%60 >= 46 {
					target += 62 - (target-pair)%60
				}
				if (target-pair)%2 != parity {
					target++
				}
				capture.wait(t, sink, target)
				start := len(capture.body)
				receipt := capture.readTeleport(t, run("tp "+stationaryPlayer+" "+dst, success))
				if receipt < target || receipt > target+4 {
					t.Fatalf("command receipt at %d after score %d", receipt, target)
				}
				capture.wait(t, sink, receipt+6)
				delay := (receipt - pair) % 2
				due := receipt + delay
				var want, got []event
				absolute := func(frame int32, ground bool) event {
					var b protocol.Buffer
					b.VarInt(id)
					var x, y, z float64
					if _, err := fmt.Sscan(dst, &x, &y, &z); err != nil {
						t.Fatal(err)
					}
					b.Double(x)
					b.Double(y)
					b.Double(z)
					b.Double(0)
					b.Double(teleportFallVelocity[frame-receipt])
					b.Double(0)
					b.Float(0)
					b.Float(0)
					b.Bool(ground)
					return event{frame, server.IDPlayEntityTeleportCB, hex.EncodeToString(b.Bytes())}
				}
				if first == server.IDPlayEntityTeleportCB {
					want = append(want, absolute(due, true))
					if air {
						phases[delay] = true
					}
				} else if first != 0 {
					want = append(want, event{due, first, hex.EncodeToString(protocol.AppendVarInt(nil, id)) + body})
				}
				if air {
					want = append(want, absolute(due+2, false))
				}
				for _, ev := range capture.body[start:] {
					got = append(got, event{ev.previous, ev.packet, hex.EncodeToString(ev.raw)})
				}
				t.Logf("destination %q command after %d, next interval after %d, packets %v", dst, receipt, due, got)
				if !slices.Equal(got, want) {
					t.Errorf("destination %q packets %v want %v", dst, got, want)
				}
			}
			step("2.5 162 0.5", 0, ids.PlayEntityTeleportCB, "", false)
			step("3.5 162 0.5", 1, ids.PlayMoveEntityPos, "10000000000001", false)
			step("4.5 162 0.5 60 12", 0, ids.PlayMoveEntityPosRot, "1000000000002a0801", false)
			step("4.5 162 0.5 120 0", 1, ids.PlayMoveEntityRot, "550001", false)
			step("4.5 162 0.5 120 0", 0, 0, "", false)
			step("4.5 172 0.5 0 0", 1, ids.PlayEntityTeleportCB, "", true)
			step("2.5 162 0.5", 0, ids.PlayEntityTeleportCB, "", false)
			step("3.5 166 0.5", 1, ids.PlayMoveEntityPos, "10004000000001", true)
			for i := 0; i < 5 && (!phases[0] || !phases[1]); i++ {
				var parity int32
				if phases[0] {
					parity = 1
				}
				step(fmt.Sprintf("%d.5 166 0.5", 4+i%2), parity, ids.PlayEntityTeleportCB, "", true)
			}
			if !phases[0] || !phases[1] {
				t.Fatalf("missing airborne command phase, observed %v", phases)
			}
		})
	}
}
