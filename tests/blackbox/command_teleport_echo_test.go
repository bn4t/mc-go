//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Observe the same player clock from both clients. A numbered tag response
// after the echo must precede the next score on the owner's connection.
func TestCommandTeleportEchoParity(t *testing.T) {
	const op = "EchoWitness"
	hosts := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2", "gamemode": "survival", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor(op, stationaryPlayer)},
		func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.GameMode, s.OpsRequired = server.GameModeSurvival, true
			s.SetOpLevel(op, 4)
			s.SetOpLevel(stationaryPlayer, 4)
		})
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			observer := airborneFrameObserver{t: t, ctx: ctx, client: compactSaveOpen(t, ctx, host.addr, 776, op)}
			defer observer.client.Close()
			const success = "commands.teleport.success.location.single"
			observer.command("tp @s 0.5 162 -4.5", success)
			observer.command("tick freeze", "commands.tick.status.frozen")
			age := observer.gameTime()
			fill := func(y1, y2 int, block string) {
				t.Helper()
				args := observer.command(fmt.Sprintf("fill 2 %d 0 5 %d 0 minecraft:%s", y1, y2, block), "commands.fill.success")
				if len(args) != 1 || unwrapComponentArgument(args[0]) != int32(4*(y2-y1+1)) {
					t.Fatalf("unexpected %s fill count %v", block, args)
				}
			}
			fill(161, 173, "stone")
			fill(162, 173, "air")
			observer.command("scoreboard objectives add "+stationaryTime+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			observer.command("scoreboard objectives setdisplay sidebar "+stationaryTime, "commands.scoreboard.objectives.display.set")
			observer.command("tick rate 2", "commands.tick.rate.success")
			actor := compactSaveOpen(t, ctx, host.addr, 776, stationaryPlayer)
			defer actor.Close()
			id := actor.EntityID
			owner := airborneFrameObserver{t: t, ctx: ctx, client: actor, tracked: stationaryPlayerFrames{id: id}}
			arena := respawnGraceProbe{t: t, ctx: ctx, c: actor}
			for _, pk := range actor.InitialPackets() {
				arena.observe(pk)
				if pk.ID == server.IDPlayUpdateScore {
					owner.tracked.read(t, []string{fmt.Sprintf("%#x:%s", pk.ID, pk.Data)})
				}
			}
			if !arena.resident {
				owner.wait("completed destination column", func(pk conformance.Packet) bool { arena.observe(pk); return arena.resident })
			}
			ids := server.LatestVersion().IDs
			capture := &observer.tracked
			capture.id = id
			observer.waitFrame(6)
			if len(capture.body) < 2 || capture.body[0].packet != ids.PlaySpawnEntity || capture.body[1].packet != ids.PlayMoveEntityPos {
				t.Fatalf("missing initial pairing: %+v", capture.body)
			}
			pair := capture.body[1].previous
			var phases [2]bool
			step := func(x, y float64, ground bool, parity, first int32) {
				t.Helper()
				dst := [3]float64{x, y, .5}
				// Avoid the independent 60-frame refresh for the full observation.
				target := capture.frame + 1
				if (target-pair)%60 >= 46 {
					target += 62 - (target-pair)%60
				}
				if (target-pair)%2 != parity {
					target++
				}
				observer.waitFrame(target)
				start := len(capture.body)
				observer.command(fmt.Sprintf("tp %s %.1f %.1f 0.5 0 0", stationaryPlayer, x, y), success)
				receipt := capture.frame
				owner.wait("absolute owner sync", func(pk conformance.Packet) bool {
					if pk.ID != server.IDPlaySyncPos {
						return false
					}
					if pose := decodeEndCreditsPose(t, pk.Data); pose != (endCreditsPose{pos: dst}) {
						t.Fatalf("sync %+v, want absolute %v", pose, dst)
					}
					return true
				})
				if receipt != owner.tracked.frame || receipt > target+4 {
					t.Fatalf("command target %d receipt %d owner %d", target, receipt, owner.tracked.frame)
				}
				airborneFrameMove(t, actor, dst, ground)
				delay := (receipt - pair) % 2
				t.Logf("echo %v ground=%t command at %d, next tracking pass in %d", dst, ground, receipt, delay)
				supported := y == 162
				velocity := func(frame int32) float64 {
					if supported && frame > 0 {
						return teleportFallVelocity[1]
					}
					return teleportFallVelocity[frame]
				}
				for i := int32(0); i <= 3; i++ {
					owner.waitFrame(receipt + i)
					sample := owner.query("teleport echo")
					// Pin the ingress and both sides of the contact transition.
					// The final query can cross one more score boundary. Check
					// the exact velocity for its actual age on the owner stream.
					offset := sample.frame - receipt
					if offset != i && !(i == 3 && offset == 4) {
						t.Fatalf("query for frame %d arrived at %d", receipt+i, sample.frame)
					}
					wantGround := ground
					if offset >= 2 {
						wantGround = supported
					}
					if sample.pos != dst || sample.ground != wantGround || sample.motion != [3]float64{0, velocity(offset), 0} {
						t.Errorf("owner after %d frames: %+v want pos %v ground %t vy %.17g", offset, sample, dst, wantGround, velocity(offset))
					}
				}
				observer.waitFrame(receipt + 5)
				var want []stationaryPlayerBodyFrame
				absolute := func(offset int32, grounded bool) {
					var b protocol.Buffer
					b.VarInt(id)
					for _, v := range dst {
						b.Double(v)
					}
					b.Double(0)
					b.Double(velocity(offset))
					b.Double(0)
					b.Float(0)
					b.Float(0)
					b.Bool(grounded)
					want = append(want, stationaryPlayerBodyFrame{ids.PlayEntityTeleportCB, receipt + offset, b.Bytes()})
				}
				if first == ids.PlayMoveEntityPos {
					// The two relative cases both move east by one block.
					var b protocol.Buffer
					b.VarInt(id)
					b.Short(4096)
					b.Short(0)
					b.Short(0)
					b.Bool(ground)
					want = append(want, stationaryPlayerBodyFrame{first, receipt + delay, b.Bytes()})
				} else {
					absolute(delay, ground)
				}
				if ground != supported {
					absolute(delay+2, supported)
				}
				if got := capture.body[start:]; !reflect.DeepEqual(got, want) {
					t.Errorf("observer at %v after %d: got %+v want %+v", dst, receipt, got, want)
				}
				if !ground && supported {
					phases[delay] = true
				}
			}
			step(2.5, 162, true, 0, ids.PlayEntityTeleportCB)
			step(3.5, 162, false, 1, ids.PlayEntityTeleportCB)
			step(4.5, 162, true, 0, ids.PlayMoveEntityPos)
			step(4.5, 172, false, 1, ids.PlayEntityTeleportCB)
			step(5.5, 172, false, 0, ids.PlayMoveEntityPos)
			step(3.5, 166, true, 1, ids.PlayEntityTeleportCB)
			step(2.5, 162, true, 0, ids.PlayEntityTeleportCB)
			step(3.5, 162, false, 0, ids.PlayEntityTeleportCB)
			if !phases[0] || !phases[1] {
				t.Fatalf("missing one stone echo phase: %v", phases)
			}
			if end := observer.gameTime(); end != age {
				t.Fatalf("world time advanced from %d to %d", age, end)
			}
		})
	}
}
