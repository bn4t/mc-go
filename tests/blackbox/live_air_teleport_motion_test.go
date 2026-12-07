//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestLiveAirTeleportMotionParity verifies that the player frames start
// ordinary air travel after command teleports into clear columns.
func TestLiveAirTeleportMotionParity(t *testing.T) {
	const operator, loaderName = "AirTeleportSetup", "AirNetherLoader"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2", "gamemode": "survival", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor(operator, stationaryPlayer, loaderName)},
		func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.GameMode, s.OpsRequired = server.GameModeSurvival, true
			s.SetOpLevel(operator, 4)
			s.SetOpLevel(stationaryPlayer, 4)
			s.SetOpLevel(loaderName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			admin := compactSaveOpen(t, ctx, endpoint.addr, 776, operator)
			defer admin.Close()
			d := movingBorderDriver{t: t, ctx: ctx, client: admin}
			movingBorderReply(t, d.command("setblock 4 161 4 minecraft:stone"), "commands.setblock.success")
			// Install and clear the exact column range with a typed changed
			// count so both worlds have the same unobstructed air volume.
			for _, material := range []string{"stone", "air"} {
				args := movingBorderReply(t, d.command("fill 4 162 4 8 170 4 minecraft:"+material), "commands.fill.success")
				if len(args) != 1 || unwrapComponentArgument(args[0]) != int32(45) {
					t.Fatalf("arena %s fill changed %#v, want all 45 cells", material, args)
				}
			}
			movingBorderReply(t, d.command("execute if block 4 161 4 minecraft:stone"), "commands.execute.conditional.pass")
			movingBorderReply(t, d.command("scoreboard objectives add "+stationaryTime+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+stationaryTime), "commands.scoreboard.objectives.display.set")
			loader := compactSaveOpen(t, ctx, endpoint.addr, 776, loaderName)
			defer loader.Close()
			prepareAirTeleportNether(t, ctx, loader)
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()

			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, stationaryPlayer)
			defer actor.Close()
			owner := airborneFrameObserver{t: t, ctx: ctx, client: actor, tracked: stationaryPlayerFrames{id: actor.EntityID}}
			arena := respawnGraceProbe{t: t, ctx: ctx, c: actor}
			for _, packet := range actor.InitialPackets() {
				arena.observe(packet)
				if packet.ID == server.IDPlayUpdateScore {
					owner.tracked.read(t, []string{fmt.Sprintf("%#x:%s", packet.ID, packet.Data)})
				}
			}
			if !arena.resident {
				owner.wait("acknowledged arena column", func(packet conformance.Packet) bool {
					arena.observe(packet)
					return arena.resident
				})
			}
			movingBorderReply(t, d.command("tick rate 2"), "commands.tick.rate.success")

			grounded := [3]float64{4.5, 162, 4.5}
			confirmLiveAirTeleport(&owner, "supported control", grounded)
			airborneFrameMove(t, actor, grounded, true)
			landed := owner.pose("supported owner after grounded movement", grounded, true)
			owner.waitFrame(landed.frame + 2)
			standing := owner.query("settled supported owner")
			if standing.pos != grounded || !standing.ground || standing.motion != ([3]float64{0, supportedColdMotionY, 0}) {
				t.Fatalf("settled supported control = %+v, want exact supported pose and downward standing motion", standing)
			}

			arrival := [3]float64{8.5, 166, 4.5}
			confirmLiveAirTeleport(&owner, "unsupported live teleport", arrival)
			// OpenPlay acknowledges position packets without sending movement.
			// Only tag queries and ordinary transport responses occur here.
			first := owner.query("confirm-only owner receipt")
			checkLiveAirTeleportOwner(t, "confirm-only owner receipt", first, arrival)
			quiet := first
			for range 3 {
				owner.waitFrame(quiet.frame + 1)
				next := owner.query("confirm-only player frame")
				checkLiveAirTeleportOwner(t, "confirm-only player frame", next, arrival)
				if next.motion[1] >= quiet.motion[1] {
					t.Errorf("confirm-only frames %d to %d: vertical motion %g -> %g, want downward progress",
						quiet.frame, next.frame, quiet.motion[1], next.motion[1])
				}
				quiet = next
			}
			d.expectAge(age)
			if quiet.ground || quiet.motion[1] >= 0 {
				t.Errorf("confirm-only frame %d, %d frames after the first receipt: OnGround=%t Motion=%v, want airborne downward travel",
					quiet.frame, quiet.frame-first.frame, quiet.ground, quiet.motion)
			}

			// Echo the last queried coordinates with an airborne ground flag.
			// The next owner query is ordered after this move on the same connection.
			airborneFrameMove(t, actor, quiet.pos, false)
			reported := owner.query("owner receipt after first airborne report")
			checkLiveAirTeleportOwner(t, "first airborne report", reported, arrival)
			if reported.ground || reported.motion[1] > quiet.motion[1] {
				t.Errorf("first airborne report interrupted travel: before=%+v after=%+v", quiet, reported)
			}
			for range 2 {
				owner.waitFrame(reported.frame + 1)
				next := owner.query("player frame after first airborne report")
				checkLiveAirTeleportOwner(t, "frame after report", next, arrival)
				if next.ground || next.motion[1] >= reported.motion[1] {
					t.Errorf("after report, frames %d to %d: OnGround=%t MotionY=%g -> %g, want airborne downward progress",
						reported.frame, next.frame, next.ground, reported.motion[1], next.motion[1])
				}
				reported = next
			}
			movingBorderReply(t, d.command("tick rate 1"), "commands.tick.rate.success")
			checkAirborneCommandTeleportReset(&owner, arrival)
			checkCrossDimensionAirTeleportMotion(&owner, &d)
			d.expectAge(age)
			t.Logf("world age %d, last confirm-only sample=%+v, last sample after one airborne report=%+v", age, quiet, reported)
		})
	}
}

func prepareAirTeleportNether(t *testing.T, ctx context.Context, loader *conformance.PlayClient) {
	t.Helper()
	if err := loader.Command("execute in minecraft:the_nether run tp @s 4.5 168 4.5 0 0"); err != nil {
		t.Fatal(err)
	}
	sawRespawn, sawCenter := false, false
	readyCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if _, err := loader.WaitPacket(readyCtx, func(packet conformance.Packet) bool {
		switch packet.ID {
		case server.IDPlayRespawn:
			sawRespawn = decodeRespawnBlackbox(t, "Nether loader", packet.Data).dim == "minecraft:the_nether"
		case server.IDPlayChunkData:
			if sawRespawn {
				r := protocol.NewPacketReader(packet.Data)
				x, xErr := r.Int()
				z, zErr := r.Int()
				if xErr != nil || zErr != nil {
					t.Fatal("malformed Nether loader column")
				}
				sawCenter = sawCenter || x == 0 && z == 0
			}
		case server.IDPlayChunkBatchDone:
			return sawCenter
		}
		return false
	}); err != nil {
		t.Fatalf("Nether loader opening column: %v", err)
	}
	if err := loader.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
}

func checkCrossDimensionAirTeleportMotion(owner *airborneFrameObserver, admin *movingBorderDriver) {
	t := owner.t
	t.Helper()
	const nether = "minecraft:the_nether"
	command := "execute in " + nether + " if block 4 167 4 minecraft:air if block 4 168 4 minecraft:air"
	movingBorderReply(t, admin.command(command), "commands.execute.conditional.pass")
	owner.waitFrame(owner.tracked.frame + 3)
	before := owner.query("before cross-dimension teleport")
	if before.ground || before.motion[1] >= 0 {
		t.Fatalf("cross-dimension control needs falling motion: %+v", before)
	}
	if err := owner.client.Command("execute in " + nether + " run tp @s 4.5 168 4.5 0 0"); err != nil {
		t.Fatal(err)
	}
	arrival := [3]float64{4.5, 168, 4.5}
	sawRespawn := false
	owner.wait("Nether Respawn and arrival sync", func(packet conformance.Packet) bool {
		switch packet.ID {
		case server.IDPlayRespawn:
			respawn := decodeRespawnBlackbox(t, "airborne command Nether arrival", packet.Data)
			if sawRespawn || respawn.dim != nether {
				t.Fatalf("unexpected cross-dimension Respawn %+v", respawn)
			}
			sawRespawn = true
		case server.IDPlaySyncPos:
			if got := decodeEndCreditsPose(t, packet.Data); !sawRespawn || got != (endCreditsPose{pos: arrival}) {
				t.Fatalf("cross-dimension sync %+v after Respawn=%t, want absolute %v", got, sawRespawn, arrival)
			}
			return true
		}
		return false
	})
	after := checkTeleportMotionReset(owner, "cross-dimension arrival", arrival)
	if err := owner.client.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
	owner.waitFrame(after.frame + 2)
	next := owner.query("cross-dimension arrival after player frames")
	checkLiveAirTeleportOwner(t, "cross-dimension arrival after player frames", next, arrival)
	checkAirborneFrameRecurrence(t, after, next)
	owner.command("execute if dimension "+nether, "commands.execute.conditional.pass")
}

func checkAirborneCommandTeleportReset(owner *airborneFrameObserver, from [3]float64) {
	t := owner.t
	t.Helper()
	owner.waitFrame(owner.tracked.frame + 1)
	before := owner.query("before relative-Y teleport")
	checkLiveAirTeleportOwner(t, "before relative-Y teleport", before, from)
	if before.ground || before.motion[1] >= -.3 {
		t.Fatalf("relative-Y control needs established falling motion: %+v", before)
	}
	confirmAirTeleportSync(owner, "relative-Y", "tp @s 7.5 ~2 4.5 0 0",
		endCreditsPose{pos: [3]float64{7.5, 2, 4.5}, flags: 66})
	arrival := [3]float64{7.5, from[1] + 2, 4.5}
	after := checkTeleportMotionReset(owner, "relative-Y arrival", arrival)
	owner.waitFrame(after.frame + 1)
	next := owner.query("relative-Y arrival next frame")
	checkLiveAirTeleportOwner(t, "relative-Y arrival next frame", next, arrival)
	checkAirborneFrameRecurrence(t, after, next)

	owner.waitFrame(next.frame + 2)
	beforeAbsolute := owner.query("before absolute-Y teleport")
	if beforeAbsolute.ground || beforeAbsolute.motion[1] >= 0 {
		t.Fatalf("absolute-Y control needs falling motion: %+v", beforeAbsolute)
	}
	absolute := [3]float64{6.5, 170, 4.5}
	confirmLiveAirTeleport(owner, "absolute-Y control after relative travel", absolute)
	checkTeleportMotionReset(owner, "absolute-Y arrival", absolute)

	owner.command(`summon minecraft:armor_stand 8.5 169 4.5 {Tags:["air_teleport_destination"],Marker:1b,NoGravity:1b}`, "commands.summon.success")
	owner.waitFrame(owner.tracked.frame + 3)
	beforeEntity := owner.query("before entity-target teleport")
	if beforeEntity.ground || beforeEntity.motion[1] >= 0 {
		t.Fatalf("entity-target control needs falling motion: %+v", beforeEntity)
	}
	entity := [3]float64{8.5, 169, 4.5}
	confirmAirTeleportSync(owner, "entity-target", "tp @s @e[tag=air_teleport_destination,limit=1]", endCreditsPose{pos: entity})
	checkTeleportMotionReset(owner, "entity-target arrival", entity)
}

func checkTeleportMotionReset(owner *airborneFrameObserver, label string, position [3]float64) airborneFrameSample {
	t := owner.t
	t.Helper()
	reset := airborneFrameSample{frame: owner.tracked.frame}
	got := owner.query(label + " owner receipt")
	checkLiveAirTeleportOwner(t, label, got, position)
	if got.frame > reset.frame+1 || !got.ground {
		t.Errorf("%s frame %d grounded=%v, want grounded within one frame of sync at %d", label, got.frame, got.ground, reset.frame)
	}
	checkAirborneFrameRecurrence(t, reset, got)
	return got
}

func confirmLiveAirTeleport(owner *airborneFrameObserver, phase string, destination [3]float64) {
	owner.t.Helper()
	command := fmt.Sprintf("tp @s %g %g %g 0 0", destination[0], destination[1], destination[2])
	confirmAirTeleportSync(owner, phase, command, endCreditsPose{pos: destination})
}

func confirmAirTeleportSync(owner *airborneFrameObserver, phase, command string, want endCreditsPose) {
	owner.t.Helper()
	if err := owner.client.Command(command); err != nil {
		owner.t.Fatal(err)
	}
	owner.wait(phase+" position packet", func(packet conformance.Packet) bool {
		if packet.ID != server.IDPlaySyncPos {
			return false
		}
		pose := decodeEndCreditsPose(owner.t, packet.Data)
		id, err := protocol.NewPacketReader(packet.Data).VarInt()
		if err != nil || id < 0 || pose != want {
			owner.t.Fatalf("%s position packet id=%d pose=%+v, want %+v: %v", phase, id, pose, want, err)
		}
		owner.t.Logf("%s serialized position id=%d observed after player frame %d: %+v body=%x",
			phase, id, owner.tracked.frame, pose, packet.Data)
		return true
	})
}

func checkLiveAirTeleportOwner(t *testing.T, phase string, sample airborneFrameSample, position [3]float64) {
	t.Helper()
	if sample.pos != position || sample.motion[0] != 0 || sample.motion[2] != 0 {
		t.Errorf("%s owner at player frame %d: Pos=%v Motion=%v, want unchanged Pos=%v and no horizontal motion",
			phase, sample.frame, sample.pos, sample.motion, position)
	}
}
