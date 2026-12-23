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

func TestCommandTeleportEchoParity(t *testing.T) {
	checkCommandTeleportEcho(t, 0)
}

func TestCommandTeleportDelayedEchoParity(t *testing.T) {
	checkCommandTeleportEcho(t, 1, 2)
}

type commandTeleportReport struct {
	x, y       float64
	ground     bool
	phase, age int32
	dx, dy     float64
}

func TestCommandTeleportDisplacementParity(t *testing.T) {
	// Move after the sync, either immediately or on the first gravity step.
	// The platform ends before x=6. The two downward reports stay in air.
	checkCommandTeleportReports(t, []commandTeleportReport{
		{2.5, 162, true, 1, 0, .125, 0},
		{3.5, 162, true, 0, 0, -.125, 0},
		{4.5, 162, false, 1, 0, .125, 0},
		{5.5, 162, true, 1, 0, 1, 0},
		{4.5, 172, false, 0, 0, -.125, 0},
		{5.5, 172, false, 1, 0, .125, 0},
		{3.5, 166, true, 1, 0, .125, 0},
		{4.5, 166, false, 1, 0, .125, -.25},
		{3.5, 162, true, 1, 0, .125, 0},
		{4.5, 162, false, 1, 1, .125, 0},
		{3.5, 166, false, 1, 1, -.125, 0},
		{4.5, 166, false, 1, 1, .125, -.25},
		{3.5, 162, false, 0, 1, -.125, 0},
		{4.5, 162, false, 0, 0, .125, 0},
	})
}

func checkCommandTeleportEcho(t *testing.T, echoFrames ...int32) {
	t.Helper()
	var reports []commandTeleportReport
	for _, age := range echoFrames {
		reports = append(reports,
			commandTeleportReport{2.5, 162, true, 0, age, 0, 0},
			commandTeleportReport{3.5, 162, false, 1, age, 0, 0},
			commandTeleportReport{4.5, 162, age == 0, 0, age, 0, 0},
			commandTeleportReport{4.5, 172, false, 1, age, 0, 0},
			commandTeleportReport{5.5, 172, false, 0, age, 0, 0},
			commandTeleportReport{3.5, 166, true, 1, age, 0, 0})
		if age == 0 {
			reports = append(reports,
				commandTeleportReport{2.5, 162, true, 0, age, 0, 0},
				commandTeleportReport{3.5, 162, false, 0, age, 0, 0})
		}
	}
	checkCommandTeleportReports(t, reports)
}

// Observe the same player clock from both clients. A numbered tag response
// after the move must precede the next score on the owner's connection.
func checkCommandTeleportReports(t *testing.T, reports []commandTeleportReport) {
	t.Helper()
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
				args := observer.command(fmt.Sprintf("fill 2 %d 0 6 %d 0 minecraft:%s", y1, y2, block), "commands.fill.success")
				if len(args) != 1 || unwrapComponentArgument(args[0]) != int32(5*(y2-y1+1)) {
					t.Fatalf("unexpected %s fill count %v", block, args)
				}
			}
			fill(161, 173, "stone")
			fill(162, 173, "air")
			observer.command("setblock 6 161 0 minecraft:air", "commands.setblock.success")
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
			var previous [3]float64
			var previousGround bool
			phases := make(map[int32][2]bool)
			for _, report := range reports {
				x, y, ground, parity, echoAt := report.x, report.y, report.ground, report.phase, report.age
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
				delay := (receipt - pair) % 2
				moved := [3]float64{x + report.dx, y + report.dy, .5}
				t.Logf("teleport %v at %d, move %v ground=%t at age %d, next tracking pass in %d", dst, receipt, moved, ground, echoAt, delay)
				posAt := func(frame int32) [3]float64 {
					if frame < echoAt {
						return dst
					}
					return moved
				}
				supported := moved[1] == 162 && moved[0] < 6
				// A zero vertical step leaves the initial ground flag alone.
				// The first downward step resolves contact at age two. A later
				// report can override that result until the next downward step.
				groundAt := func(frame int32) bool {
					if frame < echoAt {
						return true
					}
					if frame == echoAt || frame < 2 {
						return ground
					}
					return supported
				}
				velocity := func(frame int32) float64 {
					if supported && frame > 0 {
						return teleportFallVelocity[1]
					}
					return teleportFallVelocity[frame]
				}
				for i := int32(0); i <= 3; i++ {
					owner.waitFrame(receipt + i)
					if i == echoAt {
						airborneFrameMove(t, actor, moved, ground)
					}
					sample := owner.query("teleport echo")
					// Pin the ingress and both sides of the contact transition.
					// The final query can cross one more score boundary. Check
					// the exact velocity for its actual age on the owner stream.
					offset := sample.frame - receipt
					if offset != i && !(i == 3 && offset == 4) {
						t.Fatalf("query for frame %d arrived at %d", receipt+i, sample.frame)
					}
					wantGround := groundAt(offset)
					if sample.pos != posAt(offset) || sample.ground != wantGround || sample.motion != [3]float64{0, velocity(offset), 0} {
						t.Errorf("owner after %d frames: %+v want pos %v ground %t vy %.17g", offset, sample, posAt(offset), wantGround, velocity(offset))
					}
				}
				observer.waitFrame(receipt + 5)
				var want []stationaryPlayerBodyFrame
				// All relative distances here are exact multiples of 1/8.
				// A change of ground flag or a ten-block drop/rise requires an
				// absolute packet. Keep the previous base across a silent interval.
				for offset := delay; offset < 5; offset += 2 {
					pos, grounded := posAt(offset), groundAt(offset)
					if pos == previous && grounded == previousGround {
						continue
					}
					var b protocol.Buffer
					b.VarInt(id)
					packet := ids.PlayEntityTeleportCB
					if dy := pos[1] - previous[1]; grounded == previousGround && dy > -8 && dy < 8 {
						packet = ids.PlayMoveEntityPos
						for axis, v := range pos {
							b.Short(int16((v - previous[axis]) * 4096))
						}
					} else {
						for _, v := range pos {
							b.Double(v)
						}
						b.Double(0)
						b.Double(velocity(offset))
						b.Double(0)
						b.Float(0)
						b.Float(0)
					}
					b.Bool(grounded)
					want = append(want, stationaryPlayerBodyFrame{packet, receipt + offset, b.Bytes()})
					previous, previousGround = pos, grounded
				}
				if got := capture.body[start:]; !reflect.DeepEqual(got, want) {
					t.Errorf("observer at %v after %d: got %+v want %+v", moved, receipt, got, want)
				}
				seen := phases[echoAt]
				if !ground && supported {
					seen[delay] = true
				}
				phases[echoAt] = seen
			}
			for age, seen := range phases {
				if seen != [2]bool{true, true} {
					t.Fatalf("missing stone report phase at age %d: %v", age, seen)
				}
			}
			if end := observer.gameTime(); end != age {
				t.Fatalf("world time advanced from %d to %d", age, end)
			}
		})
	}
}
