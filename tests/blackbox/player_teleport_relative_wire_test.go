//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestPlayerRelativeTeleportWireParity(t *testing.T) {
	const player = "RelativeTP"
	const password = "relative-teleport-fixture"
	vanillaRcon, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked")
	}
	mcgoRcon, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked")
	}
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2",
		"enable-rcon": "true", "rcon.port": fmt.Sprint(vanillaRcon), "rcon.password": password},
		map[string]string{"ops.json": opsJSONFor(player)}, func(s *server.Server) {
			s.RconAddr, s.RconPassword = fmt.Sprintf("127.0.0.1:%d", mcgoRcon), password
		})
	defer targets.cleanup()
	for _, endpoint := range []struct {
		name, addr string
		rconPort   int
	}{{"vanilla", targets.vanilla, vanillaRcon}, {"mc-go", targets.mcgo, mcgoRcon}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, player)
			driver := movingBorderDriver{t: t, ctx: ctx, client: client}
			movingBorderReply(t, driver.command("tick freeze"), "commands.tick.status.frozen")
			serial := 0
			teleport := func(t *testing.T, command string) endCreditsPose {
				t.Helper()
				if err := client.Command(command); err != nil {
					t.Fatal(err)
				}
				serial++
				var poses []endCreditsPose
				var replies []conformance.Packet
				if err := compactSaveFence(ctx, client, fmt.Sprintf("relative-teleport-%d", serial), func(packet conformance.Packet) {
					switch packet.ID {
					case server.IDPlaySyncPos:
						poses = append(poses, decodeEndCreditsPose(t, packet.Data))
					case server.IDPlaySystemChatCB:
						replies = append(replies, packet)
					}
				}); err != nil {
					t.Fatal(err)
				}
				movingBorderReply(t, replies, "commands.teleport.success.location.single")
				if len(poses) != 1 {
					t.Fatalf("%q sent %d position syncs, want 1", command, len(poses))
				}
				t.Logf("%s => %+v", command, poses[0])
				return poses[0]
			}
			for _, tc := range []struct {
				name, command string
				want          endCreditsPose
				destination   [3]float64
			}{
				{"self", "tp @s ~1.25 ~ ~-2.5 ~7 ~-10", endCreditsPose{pos: [3]float64{1.25, 0, -2.5}, yaw: 7, pitch: -10, flags: 255}, [3]float64{9.75, -58, 6}},
				{"mixed", "tp @s ~ -56 11.5 -45 ~5", endCreditsPose{pos: [3]float64{0, -56, 11.5}, yaw: -45, pitch: 5, flags: 49}, [3]float64{8.5, -56, 11.5}},
				{"keep rotation", "tp @s 7.5 -57 9.5", endCreditsPose{pos: [3]float64{7.5, -57, 9.5}, flags: 24}, [3]float64{7.5, -57, 9.5}},
				{"forked source", "execute positioned 6.5 -57 13.5 rotated 82 30 run tp @s ~1.25 ~ ~2 ~5 ~-10", endCreditsPose{pos: [3]float64{-.75, 1, 7}, yaw: 52, flags: 255}, [3]float64{7.75, -57, 15.5}},
				{"local", "execute rotated 0 0 run tp @s ^1 ^0 ^2 35 20", endCreditsPose{pos: [3]float64{1, 0, 2}, yaw: 35, pitch: 20, flags: 231}, [3]float64{9.5, -58, 10.5}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					absolute := endCreditsPose{pos: [3]float64{8.5, -58, 8.5}, yaw: 35, pitch: 20}
					if got := teleport(t, "tp @s 8.5 -58 8.5 35 20"); got != absolute {
						t.Fatalf("absolute control %+v, want %+v", got, absolute)
					}
					if got := teleport(t, tc.command); got != tc.want {
						t.Errorf("position sync %+v, want %+v", got, tc.want)
					}
					x, y, z := tc.destination[0], tc.destination[1], tc.destination[2]
					movingBorderReply(t, driver.command(fmt.Sprintf("execute if entity @s[x=%g,y=%g,z=%g,distance=..0.000001]", x, y, z)),
						"commands.execute.conditional.pass_count")
				})
			}
			t.Run("wrap rotation", func(t *testing.T) {
				teleport(t, "tp @s 8.5 -58 8.5 35 20")
				if got := teleport(t, "execute rotated -170 80 run tp @s ~ ~ ~ ~ ~30"); got != (endCreditsPose{yaw: 155, pitch: 90, flags: 255}) {
					t.Errorf("wrapped yaw and clamped pitch sync %+v", got)
				}
				if got := teleport(t, "execute rotated 0 0 run tp @s ~ ~ ~ ~ ~"); got != (endCreditsPose{yaw: 170, pitch: -90, flags: 255}) {
					t.Errorf("full-turn yaw sync %+v", got)
				}
				teleport(t, "tp @s 8.5 -58 8.5 35 80")
				if got := teleport(t, "execute rotated 35 -80 run tp @s ~ ~ ~ ~ ~"); got != (endCreditsPose{pitch: -160, flags: 255}) {
					t.Errorf("wide pitch delta across zero %+v", got)
				}
				teleport(t, "tp @s 8.5 -58 8.5 35 20")
				if got := teleport(t, "execute rotated 35 80 run tp @s ~ ~ ~ ~ ~80"); got != (endCreditsPose{pitch: 140, flags: 255}) {
					t.Errorf("wide pitch delta past vertical %+v", got)
				}
			})
			t.Run("console source", func(t *testing.T) {
				teleport(t, "tp @s 8.5 -58 8.5 35 20")
				conn := rconDial(t, fmt.Sprintf("127.0.0.1:%d", endpoint.rconPort), password)
				defer conn.Close()
				rconSend(t, conn, 1, 3, password)
				if id, kind, _ := rconPkt(t, conn); id != 1 || kind != 2 {
					t.Fatalf("RCON auth reply = (%d, %d)", id, kind)
				}
				rconSend(t, conn, 2, 2, "execute as RelativeTP at @s positioned 6.5 -57 13.5 rotated 82 30 run tp @s ~1.25 ~ ~2 ~5 ~-10")
				if id, _, reply := rconPkt(t, conn); id != 2 || !strings.Contains(reply, "Teleported RelativeTP to") {
					t.Fatalf("RCON teleport reply %d: %q", id, reply)
				}
				packet, err := client.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
				if err != nil {
					t.Fatal(err)
				}
				got := decodeEndCreditsPose(t, packet.Data)
				want := endCreditsPose{pos: [3]float64{-.75, 1, 7}, yaw: 52, flags: 255}
				t.Logf("console relative teleport => %+v", got)
				if got != want {
					t.Errorf("console position sync %+v, want %+v", got, want)
				}
				movingBorderReply(t, driver.command("execute if entity @s[x=7.75,y=-57,z=15.5,distance=..0.000001]"),
					"commands.execute.conditional.pass_count")
			})
		})
	}
}
