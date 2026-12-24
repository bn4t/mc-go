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

type teleportMoveSequence uint8

const (
	singleTeleportMove teleportMoveSequence = iota
	splitTeleportRise
	returnAfterJump
)

type commandTeleportReport struct {
	x, y       float64
	ground     bool
	phase, age int32
	dx, dy     float64
}

func (r commandTeleportReport) jump() bool {
	return r.dy > 0 && !r.ground && (r.age < 2 || r.y == 162)
}

// A second report can return to the original height and set the ground
// flag. The intervening jump still determines the motion and statistics.
func (r commandTeleportReport) finalMove(sequence teleportMoveSequence) ([3]float64, bool) {
	if sequence == returnAfterJump && r.jump() {
		return [3]float64{r.x + r.dx, r.y, .5}, true
	}
	return [3]float64{r.x + r.dx, r.y + r.dy, .5}, r.ground
}

// Measured from the command receipt on the player clock. A zero vertical
// step leaves the initial ground flag alone. The first downward step
// resolves contact at age two unless a new report overrides that frame.
func (r commandTeleportReport) expected(frame int32, sequence teleportMoveSequence) (pos [3]float64, ground bool, vy float64) {
	pos = [3]float64{r.x, r.y, .5}
	if frame < r.age {
		return pos, true, teleportFallVelocity[frame]
	}
	pos, ground = r.finalMove(sequence)
	if r.jump() {
		vy = 0.41999998688697815
		for i := r.age; i < frame; i++ {
			vy = (vy - .08) * float64(float32(.98))
		}
		return pos, ground && frame == r.age, vy
	}
	supported := pos[1] == 162 && pos[0] < 6
	if frame >= 2 && frame > r.age {
		ground = supported
	}
	if supported && frame > 0 {
		return pos, ground, teleportFallVelocity[1]
	}
	// At a 1/8 block gap, the second downward step hits the floor.
	if r.ground && pos[1] == 162.125 && frame >= 3 {
		return pos, frame == 3, teleportFallVelocity[frame-2]
	}
	return pos, ground, teleportFallVelocity[frame]
}

func TestCommandTeleportDisplacementParity(t *testing.T) {
	// Move after the sync, either immediately or on the first gravity step.
	// The platform ends before x=6. The two downward reports stay in air.
	checkCommandTeleportReports(t, singleTeleportMove, []commandTeleportReport{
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

// Repeat the same impulse from stone and during the brief ground flag
// after a teleport into air. At age two, only the stone still supports a jump.
func TestCommandTeleportRiseParity(t *testing.T) {
	checkCommandTeleportRises(t, singleTeleportMove)
}

// Split each airborne rise into two positions. Both queries must land in
// the same frame and the observer must see the same trace as a single move.
func TestCommandTeleportJumpFollowupParity(t *testing.T) {
	checkCommandTeleportRises(t, splitTeleportRise)
}

func TestCommandTeleportJumpReturnParity(t *testing.T) {
	checkCommandTeleportRises(t, returnAfterJump)
}

func checkCommandTeleportRises(t *testing.T, sequence teleportMoveSequence) {
	t.Helper()
	checkCommandTeleportReports(t, sequence, []commandTeleportReport{
		{2.5, 162, true, 0, 0, 0, 0},
		{3.5, 162, false, 1, 0, .125, .375},
		{4.5, 162, false, 0, 0, 0, .375},
		{5.5, 162, false, 1, 1, 0, .125},
		{3.5, 162, false, 0, 1, .125, .375},
		{4.5, 172, false, 0, 0, .125, .375},
		{5.5, 172, false, 1, 0, 0, .125},
		{3.5, 166, false, 1, 1, .125, .375},
		{4.5, 166, false, 0, 1, 0, .125},
		{5.5, 166, false, 1, 2, .125, .375},
		{4.5, 166, false, 0, 2, 0, .125},
		{4.5, 162, false, 1, 2, .125, .375},
		{2.5, 162, true, 1, 0, 0, .125},
		{3.5, 166, true, 0, 0, 0, .125},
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
	checkCommandTeleportReports(t, singleTeleportMove, reports)
}

// Observe the same player clock from both clients. A numbered tag response
// after the move must precede the next score on the owner's connection.
func checkCommandTeleportReports(t *testing.T, sequence teleportMoveSequence, reports []commandTeleportReport) {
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
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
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
			var rising bool
			for _, report := range reports {
				rising = rising || report.dy > 0
			}
			if rising {
				observer.command("scoreboard objectives add RiseJumps minecraft.custom:minecraft.jump", "commands.scoreboard.objectives.add.success")
			}
			// The delayed cases sample each pre-move frame as well as the
			// response to the move on the owner stream. Give the two clients
			// a full second for each round trip without changing a score bracket.
			rate := 2
			for _, report := range reports {
				if report.age > 0 {
					rate = 1
					break
				}
			}
			observer.command(fmt.Sprintf("tick rate %d", rate), "commands.tick.rate.success")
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
			owner.captureJump, observer.captureJump = rising, rising
			var jumps int32
			var exhaustion float32
			var previous [3]float64
			var previousGround bool
			phases := make(map[int32][2]bool)
			for _, report := range reports {
				x, y, parity, echoAt := report.x, report.y, report.phase, report.age
				dst := [3]float64{x, y, .5}
				// Avoid the independent 60-frame refresh for the full observation.
				target := capture.frame + 1
				if (target-pair)%60 >= 46 {
					target += 62 - (target-pair)%60
				}
				if (target-pair)%2 != parity {
					target++
				}
				// Skipping the periodic refresh can leave more than twelve
				// seconds between reports at 1 TPS. Keep both clients reading
				// scores and keepalives during that quiet interval.
				for capture.frame+4 < target {
					next := capture.frame + 4
					observer.waitFrame(next)
					owner.waitFrame(next)
				}
				observer.waitFrame(target)
				start, ownerStart := len(capture.body), len(owner.tracked.body)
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
				moved, ground := report.finalMove(sequence)
				t.Logf("teleport %v at %d, move %v ground=%t at age %d, next tracking pass in %d", dst, receipt, moved, ground, echoAt, delay)
				jump := report.jump()
				firstPos := [3]float64{x, y + .0625, .5}
				for i := int32(0); i <= 3; i++ {
					owner.waitFrame(receipt + i)
					var intermediate int32
					if i == echoAt {
						if sequence != singleTeleportMove && report.dy > 0 && !report.ground {
							airborneFrameMove(t, actor, firstPos, false)
							intermediate = owner.sendQuery()
						}
						airborneFrameMove(t, actor, moved, ground)
						if jump {
							jumps++
							exhaustion += .05
						}
					}
					final := owner.sendQuery()
					if intermediate != 0 {
						first := owner.readQuery("first rise", intermediate)
						_, _, vy := report.expected(i, sequence)
						if first.frame != receipt+i || first.pos != firstPos || first.ground ||
							first.motion != [3]float64{0, vy, 0} || first.exhaustion != exhaustion {
							t.Fatalf("first rise %+v want frame %d at %v airborne vy %g exhaustion %g",
								first, receipt+i, firstPos, vy, exhaustion)
						}
					}
					sample := owner.readQuery("teleport echo", final)
					// Pin the ingress and both sides of the contact transition.
					// The final query can cross one more score boundary. Check
					// the exact velocity for its actual age on the owner stream.
					offset := sample.frame - receipt
					if offset != i && !(i == 3 && offset == 4) {
						t.Fatalf("query for frame %d arrived at %d", receipt+i, sample.frame)
					}
					if rising && sample.exhaustion != exhaustion {
						t.Errorf("owner frame %d exhaustion %g want %g", sample.frame, sample.exhaustion, exhaustion)
					}
					wantPos, wantGround, wantVY := report.expected(offset, sequence)
					if sample.pos != wantPos || sample.ground != wantGround || sample.motion != [3]float64{0, wantVY, 0} {
						t.Errorf("owner after %d frames: %+v want pos %v ground %t vy %.17g", offset, sample, wantPos, wantGround, wantVY)
					}
				}
				observer.waitFrame(receipt + 5)
				if rising {
					owner.waitFrame(receipt + 5)
					if got := owner.tracked.body[ownerStart:]; len(got) != 0 {
						t.Errorf("unexpected owner motion packets %+v", got)
					}
					if jumps > 0 {
						args := observer.command("scoreboard players get "+stationaryPlayer+" RiseJumps", "commands.scoreboard.players.get.success")
						if len(args) != 3 || unwrapComponentArgument(args[1]) != jumps {
							t.Errorf("jump count after %v: got %v want %d", moved, args, jumps)
						}
					}
				}
				var want []stationaryPlayerBodyFrame
				// All relative distances here are exact multiples of 1/8.
				// A change of ground flag or a ten-block drop/rise requires an
				// absolute packet. Keep the previous base across a silent interval.
				for offset := int32(0); offset < 5; offset++ {
					// A jump opens tracking even off the regular two-frame interval.
					// Only the first of these equal impulses sends a velocity packet.
					if jump && offset == echoAt {
						if jumps == 1 {
							raw := append(protocol.AppendVarInt(nil, id), 0xf9, 0xff, 0x7f, 0xff, 0x6b, 0x81)
							want = append(want, stationaryPlayerBodyFrame{ids.PlaySetEntityMotion, receipt + offset, raw})
						}
					} else if offset%2 != delay {
						continue
					}
					pos, grounded, vy := report.expected(offset, sequence)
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
						b.Double(vy)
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
				if !report.ground && ((!rising && moved[1] == 162 && moved[0] < 6) || (rising && y > 162)) {
					seen[delay] = true
				}
				phases[echoAt] = seen
			}
			for age, seen := range phases {
				if seen != [2]bool{true, true} {
					t.Fatalf("missing report phase at age %d: %v", age, seen)
				}
			}
			if end := observer.gameTime(); end != age {
				t.Fatalf("world time advanced from %d to %d", age, end)
			}
		})
	}
}
