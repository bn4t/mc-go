//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerSupportedLandingParity(t *testing.T) {
	const watcher, jumps = "SupportWatch", "SupportJumps"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(watcher, stationaryPlayer)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(watcher, 4)
			s.SetOpLevel(stationaryPlayer, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			viewer := compactSaveOpen(t, ctx, endpoint.addr, 776, watcher)
			defer viewer.Close()
			observer := airborneFrameObserver{t: t, ctx: ctx, client: viewer}
			observer.command("fill -3 161 -6 4 161 2 minecraft:stone", "commands.fill.success")
			observer.command("tp @s 0.5 162 -4.5 0 0", "commands.teleport.success.location.single")
			observer.command("scoreboard objectives add "+stationaryTime+" minecraft.custom:minecraft.play_time",
				"commands.scoreboard.objectives.add.success")
			observer.command("scoreboard objectives setdisplay sidebar "+stationaryTime,
				"commands.scoreboard.objectives.display.set")
			observer.command("scoreboard objectives add "+jumps+" minecraft.custom:minecraft.jump",
				"commands.scoreboard.objectives.add.success")

			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, stationaryPlayer)
			defer actor.Close()
			observer.tracked.id = actor.EntityID
			owner := airborneFrameObserver{t: t, ctx: ctx, client: actor, tracked: stationaryPlayerFrames{id: actor.EntityID}}
			for _, p := range actor.InitialPackets() {
				if p.ID == server.IDPlayUpdateScore {
					owner.tracked.read(t, []string{fmt.Sprintf("%#x:%s", p.ID, p.Data)})
				}
			}
			resting := [3]float64{0, math.Float64frombits(0xbfb41205c28f5c29), 0}
			setup := func(x float64) [3]float64 {
				t.Helper()
				first := len(observer.tracked.body)
				observer.command(fmt.Sprintf("tp %s %g 162 0.5 0 0", stationaryPlayer, x), "commands.teleport.success.location.single")
				observer.command(fmt.Sprintf("execute if block %g 161 0 minecraft:stone", x-.5), "commands.execute.conditional.pass")
				pos := [3]float64{x, 162, .5}
				owner.wait("supported position sync", func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySyncPos {
						return false
					}
					x, y, z, ok := parseSyncPos(p.Data)
					return ok && [3]float64{x, y, z} == pos
				})
				airborneFrameMove(t, actor, pos, true)
				observer.waitFrame(observer.tracked.frame + 6)
				checkSupportedMotion(t, "owner grounded before input", owner.pose("grounded setup", pos, true).motion, resting)
				checkSupportedMotion(t, "observer grounded before input", observer.pose("grounded setup", pos, true).motion, resting)
				observer.waitFrame(observer.tracked.frame + 1)
				requireGroundedTrackerBase(t, observer.tracked.body, first, pos)
				return pos
			}
			jumpCommand := "scoreboard players get " + stationaryPlayer + " " + jumps
			jumpCount := func() int32 {
				t.Helper()
				args := observer.command(jumpCommand, "commands.scoreboard.players.get.success")
				if len(args) == 3 {
					if count, ok := unwrapComponentArgument(args[1]).(int32); ok {
						return count
					}
				}
				t.Fatalf("invalid typed Jump statistic receipt %#v", args)
				return 0
			}

			floor := setup(.5)
			observer.command(jumpCommand, "commands.scoreboard.players.get.null")
			up := floor
			up[1] += .42
			airborneFrameMove(t, actor, up, false)
			owner.pose("supported takeoff", up, false)
			takeoff := observer.pose("supported takeoff", up, false)
			observer.waitFrame(takeoff.frame + 4)
			before := observer.pose("before landing", up, false)
			observer.waitFrame(before.frame + 1)
			ownerBefore := owner.pose("before landing", up, false)
			start := len(observer.tracked.body)
			airborneFrameMove(t, actor, floor, true)
			ingress := owner.query("landing ingress")
			if ingress.pos != floor || !ingress.ground {
				t.Fatalf("landing ingress Pos=%v OnGround=%t, want %v and ground", ingress.pos, ingress.ground, floor)
			}
			if ownerBefore.frame == ingress.frame {
				checkSupportedMotion(t, "same-frame landing ingress", ingress.motion, ownerBefore.motion)
			}
			first := observer.pose("first observed landing", floor, true)
			bodyAtFirst := len(observer.tracked.body) - start
			observer.waitFrame(first.frame + 5)
			settled := observer.pose("landed after player frames", floor, true)
			ownerSettled := owner.pose("landed after player frames", floor, true)
			observer.waitFrame(settled.frame + 1)
			owner.waitFrame(ownerSettled.frame + 1)

			if event, index, ok := findSupportedAbsolute(observer.tracked.body[start:], floor, true); ok {
				// The ground flag can reach the tracker before or after the
				// first supported player frame settles the velocity.
				active := func(frame int32) [3]float64 {
					t.Helper()
					if frame < before.frame {
						t.Fatalf("landing frame %d precedes pre-landing sample at %d", frame, before.frame)
					}
					y := before.motion[1]
					for n := before.frame; n < frame; n++ {
						y = (y - .08) * float64(float32(.98))
					}
					return [3]float64{0, y, 0}
				}
				restingPacket := bytes.Equal(event.raw, supportedAbsolutePayload(actor.EntityID, floor, resting, true))
				if !restingPacket {
					checkSupportedAbsolute(t, actor.EntityID, event, floor, active(event.previous), true)
				}
				ingressResting := supportedMotionEqual(ingress.motion, resting)
				if !ingressResting {
					checkSupportedMotion(t, "landing owner active sample", ingress.motion, active(ingress.frame))
				}
				firstResting := supportedMotionEqual(first.motion, resting)
				if !firstResting {
					checkSupportedMotion(t, "landing observer active sample", first.motion, active(first.frame))
				}
				if ingressResting && (!firstResting || !restingPacket && event.previous > ingress.frame) {
					t.Error("landing returned to airborne velocity after the owner sampled resting motion")
				}
				packetBeforeFirst := index < bodyAtFirst
				if packetBeforeFirst && restingPacket && !firstResting ||
					!packetBeforeFirst && !restingPacket && firstResting {
					t.Error("landing returned to airborne velocity after resting motion on the observer stream")
				}
			} else {
				t.Errorf("missing grounded landing absolute for %v: %#v", floor, observer.tracked.body[start:])
			}
			checkSupportedMotion(t, "observer settled after landing", settled.motion, resting)
			checkSupportedMotion(t, "owner settled after landing", ownerSettled.motion, resting)
			if got := jumpCount(); got != 1 {
				t.Errorf("Jump statistic after supported takeoff and landing = %d, want 1", got)
			}

			pos := setup(1.5)
			jumpsBefore := jumpCount()
			sawRelease := false
			for attempt := 0; attempt < 3 && !sawRelease; attempt++ {
				ready := owner.pose("before same-height claim", pos, true)
				start = len(observer.tracked.body)
				airborneFrameMove(t, actor, pos, false)
				claim := owner.query("same-height airborne claim")
				if claim.pos != pos {
					t.Fatalf("same-height input changed owner Pos to %v, want %v", claim.pos, pos)
				}
				checkSupportedMotion(t, "same-height owner ingress", claim.motion, resting)
				initial := observer.query("same-height first observed")
				if initial.pos != pos {
					t.Fatalf("same-height input changed observed Pos to %v, want %v", initial.pos, pos)
				}
				checkSupportedMotion(t, "same-height first observed", initial.motion, resting)
				observer.waitFrame(initial.frame + 5)
				recovered := observer.query("ground recovery")
				ownerRecovered := owner.query("ground recovery")
				observer.waitFrame(recovered.frame + 1)
				owner.waitFrame(ownerRecovered.frame + 1)
				for _, sample := range []airborneFrameSample{recovered, ownerRecovered} {
					if sample.pos != pos || !sample.ground {
						t.Errorf("supported frame %d Pos=%v OnGround=%t, want unchanged %v and ground", sample.frame, sample.pos, sample.ground, pos)
					}
					checkSupportedMotion(t, "same-height ground recovery", sample.motion, resting)
				}
				pair := checkSupportedClaimPackets(t, actor.EntityID, pos, resting, observer.tracked.body[start:])
				if claim.ground && claim.frame == ready.frame {
					t.Errorf("owner OnGround remained true through the same-height claim in player frame %d", claim.frame)
					break
				}
				sawRelease = !claim.ground || !initial.ground || pair
			}
			if !sawRelease {
				t.Error("same-height claims did not expose the transient airborne flag")
			}
			if got := jumpCount(); got != jumpsBefore {
				t.Errorf("Jump statistic after same-height claim changed from %d to %d", jumpsBefore, got)
			}
		})
	}
}

func checkSupportedMotion(t *testing.T, label string, got, want [3]float64) {
	t.Helper()
	if !supportedMotionEqual(got, want) {
		t.Errorf("%s Motion=%v, want %v", label, got, want)
	}
}

func supportedMotionEqual(got, want [3]float64) bool {
	for i, v := range got {
		if math.Float64bits(v) != math.Float64bits(want[i]) {
			return false
		}
	}
	return true
}

func findSupportedAbsolute(events []stationaryPlayerBodyFrame, pos [3]float64, ground bool) (stationaryPlayerBodyFrame, int, bool) {
	for i, event := range events {
		if event.packet != server.LatestVersion().IDs.PlayEntityTeleportCB {
			continue
		}
		x, y, z, ok := ftAbsolutePos(event.raw)
		if ok && [3]float64{x, y, z} == pos && (event.raw[len(event.raw)-1] == 1) == ground {
			return event, i, true
		}
	}
	return stationaryPlayerBodyFrame{}, 0, false
}

func checkSupportedAbsolute(t *testing.T, id int32, event stationaryPlayerBodyFrame, pos, motion [3]float64, ground bool) {
	t.Helper()
	want := supportedAbsolutePayload(id, pos, motion, ground)
	if !bytes.Equal(event.raw, want) {
		t.Errorf("observer absolute at player frame bracket (%d,%d) is %x, want %x",
			event.previous, event.frame(), event.raw, want)
	}
}

func supportedAbsolutePayload(id int32, pos, motion [3]float64, ground bool) []byte {
	var want protocol.Buffer
	want.VarInt(id)
	for _, coordinate := range pos {
		want.Double(coordinate)
	}
	for _, velocity := range motion {
		want.Double(velocity)
	}
	want.Float(0)
	want.Float(0)
	want.Bool(ground)
	return want.Bytes()
}

func checkSupportedClaimPackets(t *testing.T, id int32, pos, resting [3]float64, events []stationaryPlayerBodyFrame) bool {
	t.Helper()
	ids := server.LatestVersion().IDs
	var absolutes []stationaryPlayerBodyFrame
	for _, event := range events {
		switch event.packet {
		case ids.PlayEntityTeleportCB:
			absolutes = append(absolutes, event)
		case ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot:
			if !ftZeroDelta(event.raw) || event.raw[len(event.raw)-1] != 1 {
				t.Errorf("unexpected relative packet during same-height claim: %#x/%x", event.packet, event.raw)
			}
		case ids.PlayMoveEntityRot:
			if len(event.raw) == 0 || event.raw[len(event.raw)-1] != 1 {
				t.Errorf("unexpected rotation ground flag during same-height claim: %#x/%x", event.packet, event.raw)
			}
		case ids.PlaySpawnEntity:
			t.Errorf("unexpected player re-pairing during same-height claim: %#x/%x", event.packet, event.raw)
		}
	}
	switch len(absolutes) {
	case 0:
		t.Log("tracker kept the grounded observer pose across the transient claim")
		return false
	case 2:
		checkSupportedAbsolute(t, id, absolutes[0], pos, resting, false)
		checkSupportedAbsolute(t, id, absolutes[1], pos, resting, true)
		return true
	default:
		t.Errorf("same-height claim produced %d observer absolutes, want none or an ordered release and recovery pair", len(absolutes))
		return false
	}
}
