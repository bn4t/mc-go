//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestEntityTargetTeleportParity(t *testing.T) {
	const actorName, anchorName = "TpEntityActor", "TpEntityAnchor"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName, anchorName)}, nil)
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			defer actor.Close()
			anchor := compactSaveOpen(t, ctx, endpoint.addr, 776, anchorName)
			defer anchor.Close()
			command := func(text, reply string) []any {
				t.Helper()
				return movingBorderReply(t, capturePlayCommand(t, actor, text), reply)
			}
			syncPose := func(client *conformance.PlayClient, command, reply string, want endCreditsPose) {
				t.Helper()
				packets := capturePlayCommand(t, client, command, server.IDPlaySyncPos)
				movingBorderReply(t, packets, reply)
				var poses []endCreditsPose
				for _, packet := range packets {
					if packet.ID == server.IDPlaySyncPos {
						poses = append(poses, decodeEndCreditsPose(t, packet.Data))
					}
				}
				t.Logf("%s => %+v", command, poses)
				if len(poses) != 1 || poses[0] != want {
					t.Errorf("%s position syncs %+v, want one %+v", command, poses, want)
				}
			}
			checkPose := func(selector string, want endCreditsPose) {
				t.Helper()
				args := command("data get entity "+selector+" Rotation", "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("%s rotation query arguments %+v", selector, args)
				}
				wantAngles := [2]float32{want.yaw, want.pitch}
				if got := playerRotationPairBB(playerRotationTextBB(args[1])); got != wantAngles {
					t.Errorf("%s live rotation %v, want %v", selector, got, wantAngles)
				}
				// Anchor the exact distance query without changing the
				// selector's own tag or name constraints.
				x, y, z := want.pos[0], want.pos[1], want.pos[2]
				positionSelector := strings.TrimSuffix(selector, "]") + ",distance=..0.000001]"
				command(fmt.Sprintf("execute positioned %g %g %g if entity %s", x, y, z, positionSelector),
					"commands.execute.conditional.pass_count")
			}

			command("tick freeze", "commands.tick.status.frozen")
			syncPose(actor, "tp @s 4.5 -58 4.5 33 15", "commands.teleport.success.location.single",
				endCreditsPose{pos: [3]float64{4.5, -58, 4.5}, yaw: 33, pitch: 15})
			entityDestination := endCreditsPose{pos: [3]float64{8.25, -55, 7.75}, yaw: -123.5, pitch: 27.25}
			command(`summon minecraft:armor_stand 8.25 -55 7.75 {Tags:["teleport_target"],Marker:1b,NoGravity:1b,Rotation:[-123.5f,27.25f]}`,
				"commands.summon.success")
			const target = "@e[tag=teleport_target,limit=1]"
			checkPose(target, entityDestination)
			syncPose(actor, "tp "+target, "commands.teleport.success.entity.single", entityDestination)
			checkPose("@a[name=TpEntityActor,limit=1]", entityDestination)

			playerDestination := endCreditsPose{pos: [3]float64{9.25, -56, 10.75}, yaw: 75.5, pitch: -31.25}
			syncPose(anchor, "tp @s 9.25 -56 10.75 75.5 -31.25", "commands.teleport.success.location.single", playerDestination)
			checkPose("@a[name=TpEntityAnchor,limit=1]", playerDestination)
			syncPose(actor, "execute rotated 95 -38 run tp @s "+anchorName, "commands.teleport.success.entity.single", playerDestination)
			checkPose("@a[name=TpEntityActor,limit=1]", playerDestination)

			command(`summon minecraft:armor_stand 4.5 -58 4.5 {Tags:["teleport_mover"],Marker:1b,NoGravity:1b,Rotation:[120.0f,-25.0f]}`,
				"commands.summon.success")
			const mover = "@e[tag=teleport_mover,limit=1]"
			checkPose(mover, endCreditsPose{pos: [3]float64{4.5, -58, 4.5}, yaw: 120, pitch: -25})
			command("tp "+mover+" "+target, "commands.teleport.success.entity.single")
			checkPose(mover, entityDestination)

			boatPosition := [3]float64{10.5, -56, 11.5}
			vehicle := summonTeleportBoat(t, ctx, anchor, boatPosition)
			command("ride @s mount @e[tag=TeleportBoat,limit=1]", "commands.ride.mount.success")
			mounted := []int32{actor.EntityID}
			waitTeleportPassengers(t, ctx, anchor, vehicle, mounted, nil)
			syncPose(actor, "tp @s "+target, "commands.teleport.success.entity.single", entityDestination)
			checkPose("@a[name=TpEntityActor,limit=1]", entityDestination)
			command("ride @s dismount", "commands.ride.not_riding")
			waitTeleportPassengers(t, ctx, anchor, vehicle, nil, mounted)
			checkPose("@e[tag=TeleportBoat,limit=1]", endCreditsPose{pos: boatPosition})

			command("ride @s mount @e[tag=TeleportBoat,limit=1]", "commands.ride.mount.success")
			waitTeleportPassengers(t, ctx, anchor, vehicle, mounted, nil)
			seatX := command("data get entity @s Pos[0]", "commands.data.entity.query")
			if len(seatX) != 2 || playerRotationTextBB(seatX[1]) != "10.5d" {
				t.Fatalf("mounted X query %+v, want 10.5d", seatX)
			}
			syncPose(actor, "execute positioned 12.5 -55 9.5 run tp @s ~1.25 -54 7.5 -35 13",
				"commands.teleport.success.location.single",
				endCreditsPose{pos: [3]float64{3.25, -54, 7.5}, yaw: -35, pitch: 13, flags: 33})
			checkPose("@a[name=TpEntityActor,limit=1]", endCreditsPose{pos: [3]float64{13.75, -54, 7.5}, yaw: -35, pitch: 13})
			command("ride @s dismount", "commands.ride.not_riding")
			waitTeleportPassengers(t, ctx, anchor, vehicle, nil, mounted)
			checkPose("@e[tag=TeleportBoat,limit=1]", endCreditsPose{pos: boatPosition})
		})
	}
}

func TestCrossDimensionTeleportCommandParity(t *testing.T) {
	const actorName, anchorName = "CrossTPActor", "CrossTPAnchor"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2", "level-seed": "1"},
		map[string]string{"ops.json": opsJSONFor(actorName, anchorName)}, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance, s.WorldSeed = 2, 2, 1
		})
	defer targets.cleanup()

	type arrival struct {
		dimension string
		pose      endCreditsPose
		column    [2]int32
	}
	var reference []respawnFields
	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			anchor := compactSaveOpen(t, ctx, endpoint.addr, 776, anchorName)
			travel := func(client *conformance.PlayClient, command, reply string, want arrival, wirePose endCreditsPose) respawnFields {
				t.Helper()
				var respawn respawnFields
				arrivalCtx, done := context.WithTimeout(ctx, 75*time.Second)
				defer done()
				columns, batches := 0, 0
				seenRespawn, seenSync, seenColumn, seenBatch := false, false, false, false
				inspect := func(packet conformance.Packet) bool {
					switch packet.ID {
					case server.IDPlayRespawn:
						if seenRespawn {
							t.Fatal("duplicate Respawn during", command)
						}
						seenRespawn = true
						respawn = decodeRespawnBlackbox(t, command, packet.Data)
						if respawn.dim != want.dimension || respawn.dataKept != 3 {
							t.Fatalf("%s Respawn %+v, want dimension %s and kept mask 3", command, respawn, want.dimension)
						}
					case server.IDPlaySyncPos:
						got := decodeEndCreditsPose(t, packet.Data)
						if !seenRespawn || seenSync {
							t.Fatalf("%s unexpected position sync %+v", command, got)
						}
						if got != wirePose {
							t.Errorf("%s position sync %+v, want %+v", command, got, wirePose)
						}
						t.Logf("%s position sync: %+v", command, got)
						seenSync = true
					case server.IDPlayChunkData:
						if !seenSync {
							break
						}
						r := protocol.NewPacketReader(packet.Data)
						x, xErr := r.Int()
						z, zErr := r.Int()
						if xErr != nil || zErr != nil {
							t.Fatal("malformed destination chunk header")
						}
						columns++
						seenColumn = seenColumn || [2]int32{x, z} == want.column
					case server.IDPlayChunkBatchDone:
						if seenSync {
							batches++
						}
						seenBatch = seenBatch || seenColumn
					}
					return seenBatch
				}
				packets := capturePlayCommandWithin(t, client, command, time.Minute, server.IDPlayRespawn, server.IDPlaySyncPos, server.IDPlayChunkData, server.IDPlayChunkBatchDone)
				movingBorderReply(t, packets, reply)
				for _, p := range packets {
					inspect(p)
				}
				if !seenBatch {
					if _, err := client.WaitPacket(arrivalCtx, inspect); err != nil {
						t.Fatalf("%s destination column %v after Respawn=%t sync=%t columns=%d batches=%d in batch=%t: %v", command, want.column, seenRespawn, seenSync, columns, batches, seenColumn, err)
					}
				}
				if err := client.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
					t.Fatal(err)
				}
				t.Logf("%s => respawn=%+v destination column=%v after %d columns and %d batches", command, respawn, want.column, columns, batches)
				return respawn
			}
			check := func(client *conformance.PlayClient, want arrival) {
				t.Helper()
				x, y, z := want.pose.pos[0], want.pose.pos[1], want.pose.pos[2]
				command := fmt.Sprintf("execute if dimension %s if entity @s[x=%g,y=%g,z=%g,distance=..0.000001]", want.dimension, x, y, z)
				movingBorderReply(t, capturePlayCommand(t, client, command), "commands.execute.conditional.pass_count")
				args := movingBorderReply(t, capturePlayCommand(t, client, "data get entity @s Rotation"), "commands.data.entity.query")
				if len(args) != 2 || playerRotationPairBB(playerRotationTextBB(args[1])) != ([2]float32{want.pose.yaw, want.pose.pitch}) {
					t.Fatalf("%s live rotation %+v, want (%v,%v)", want.dimension, args, want.pose.yaw, want.pose.pitch)
				}
			}

			movingBorderReply(t, capturePlayCommand(t, actor, "tick freeze"), "commands.tick.status.frozen")
			nether := arrival{"minecraft:the_nether", endCreditsPose{pos: [3]float64{56.5, 70, -40.5}, yaw: 53.5, pitch: -27.25}, [2]int32{3, -3}}
			overworld := arrival{"minecraft:overworld", endCreditsPose{pos: [3]float64{-37.5, -56, 43.5}, yaw: -128.75, pitch: 31.5}, [2]int32{-3, 2}}
			for i, dest := range []arrival{nether, overworld} {
				x, y, z := dest.pose.pos[0], dest.pose.pos[1], dest.pose.pos[2]
				command := fmt.Sprintf("execute in %s run tp @s %g %g %g %g %g", dest.dimension, x, y, z, dest.pose.yaw, dest.pose.pitch)
				travel(anchor, command, "commands.teleport.success.location.single", dest, dest.pose)
				check(anchor, dest)
				respawn := travel(actor, "tp @s "+anchorName, "commands.teleport.success.entity.single", dest, dest.pose)
				if endpoint.name == "vanilla" {
					reference = append(reference, respawn)
				} else if i >= len(reference) || respawn != reference[i] {
					t.Errorf("%s Respawn %+v, official receipts %+v", dest.dimension, respawn, reference)
				}
				check(actor, dest)
			}
			movingBorderReply(t, capturePlayCommand(t, actor, "tp @s -37.5 -56 43.5 12 -6"), "commands.teleport.success.location.single")
			before := overworld
			before.pose.yaw, before.pose.pitch = 12, -6
			check(actor, before)
			wire := nether.pose
			wire.yaw, wire.pitch, wire.flags = 41.5, -21.25, 248
			respawn := travel(actor, "execute in minecraft:the_nether positioned 54.5 70 -39.5 rotated 45 -25 run tp @s ~2 ~ ~-1 ~8.5 ~-2.25",
				"commands.teleport.success.location.single", nether, wire)
			if len(reference) > 0 && respawn != reference[0] {
				t.Errorf("relative command Respawn %+v, official Nether receipt %+v", respawn, reference[0])
			}
			check(actor, nether)

			source := arrival{"minecraft:the_nether", endCreditsPose{pos: [3]float64{56.5, 140, -40.5}}, nether.column}
			travel(anchor, "execute in minecraft:the_nether run tp @s 56.5 140 -40.5 0 0",
				"commands.teleport.success.location.single", source, source.pose)
			check(anchor, source)
			movingBorderReply(t, capturePlayCommand(t, actor, "tp @s 56.5 140 -40.5 0 0"), "commands.teleport.success.location.single")
			check(actor, source)
			vehicle := summonTeleportBoat(t, ctx, anchor, [3]float64{57.5, 140, -40.5})
			movingBorderReply(t, capturePlayCommand(t, actor, "ride @s mount @e[tag=TeleportBoat,limit=1]"), "commands.ride.mount.success")
			mounted := []int32{actor.EntityID}
			waitTeleportPassengers(t, ctx, anchor, vehicle, mounted, nil)

			respawn = travel(actor, "execute in minecraft:overworld run tp @s -37.5 -56 43.5 -128.75 31.5",
				"commands.teleport.success.location.single", overworld, overworld.pose)
			if len(reference) > 1 && respawn != reference[1] {
				t.Errorf("mounted command Respawn %+v, official Overworld receipt %+v", respawn, reference[1])
			}
			check(actor, overworld)
			movingBorderReply(t, capturePlayCommand(t, actor, "ride @s dismount"), "commands.ride.not_riding")
			waitTeleportPassengers(t, ctx, anchor, vehicle, nil, mounted)
			movingBorderReply(t, capturePlayCommand(t, anchor,
				"execute if entity @e[type=minecraft:oak_boat,tag=TeleportBoat,x=57.5,y=140,z=-40.5,distance=..0.000001]"),
				"commands.execute.conditional.pass_count")
		})
	}
}

func TestMountedVehicleCrossDimensionCommandParity(t *testing.T) {
	const riderName, watcherName = "BoatTPRider", "BoatTPWatcher"
	const boat = "@e[type=minecraft:oak_boat,tag=TeleportBoat,limit=1]"
	const nether = "minecraft:the_nether"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2", "level-seed": "1"},
		map[string]string{"ops.json": opsJSONFor(riderName, watcherName)}, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance, s.WorldSeed = 2, 2, 1
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			watcher := compactSaveOpen(t, ctx, endpoint.addr, 776, watcherName)
			defer watcher.Close()
			rider := compactSaveOpen(t, ctx, endpoint.addr, 776, riderName)
			defer rider.Close()

			movingBorderReply(t, capturePlayCommand(t, watcher, "tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, capturePlayCommand(t, watcher, "tp @s 4.5 -54 4.5 0 0"), "commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, rider, "tp @s 6.5 -54 4.5 0 0"), "commands.teleport.success.location.single")
			sourceID := summonTeleportBoat(t, ctx, watcher, [3]float64{6.5, -54, 7.5})
			originalUUID := boatCommandUUID(t, watcher, boat)
			movingBorderReply(t, capturePlayCommand(t, rider, "ride @s mount "+boat), "commands.ride.mount.success")
			mounted := []int32{rider.EntityID}
			waitTeleportPassengers(t, ctx, watcher, sourceID, mounted, nil)

			command := "execute as " + boat + " in " + nether + " run tp @s 20.5 140 36.5 0 0"
			// A new Nether destination can take longer than a short command poll.
			sourcePackets := capturePlayCommandWithin(t, watcher, command, time.Minute, server.IDPlayRemoveEntity)
			movingBorderReply(t, sourcePackets, "commands.teleport.success.location.single")

			boatType := mustEType(t, "oak_boat")
			var respawn, loadedColumn, loadedBatch, requested, moved bool
			var destinationID int32
			var paired []int32
			wantSyncs := []endCreditsPose{
				{pos: [3]float64{6.5, -53.4375, 7.5}, flags: 504},
				{pos: [3]float64{20.5, 140.5625, 36.5}},
				{pos: [3]float64{20.5, 139.5875, 36.5}, flags: 24},
			}
			syncs := 0
			arrivalCtx, arrivalCancel := context.WithTimeout(ctx, 20*time.Second)
			defer arrivalCancel()
			if _, err := rider.WaitPacket(arrivalCtx, func(p conformance.Packet) bool {
				switch p.ID {
				case server.IDPlayRespawn:
					got := decodeRespawnBlackbox(t, "mounted boat rider", p.Data)
					if syncs != 1 || respawn || got.dim != nether || got.dataKept != 3 {
						t.Fatalf("mounted rider unexpected Respawn: %+v", got)
					}
					respawn = true
				case server.IDPlaySyncPos:
					got := decodeEndCreditsPose(t, p.Data)
					t.Logf("mounted rider sync after Respawn=%t: %+v", respawn, got)
					if syncs >= len(wantSyncs) || got != wantSyncs[syncs] || respawn != (syncs > 0) {
						t.Fatalf("mounted rider unexpected sync %d: %+v", syncs+1, got)
					}
					syncs++
				case server.IDPlayChunkData:
					if respawn {
						r := protocol.NewPacketReader(p.Data)
						x, xErr := r.Int()
						z, zErr := r.Int()
						if xErr != nil || zErr != nil {
							t.Fatal("malformed mounted arrival column")
						}
						loadedColumn = loadedColumn || x == 1 && z == 2
					}
				case server.IDPlayChunkBatchDone:
					loadedBatch = loadedBatch || loadedColumn
				case server.IDPlaySystemChatCB:
					if requested && !moved && chatKey(p.Data) == "commands.list.players" {
						// The last sync sets all three coordinates absolutely. Terrain
						// readiness and a command round trip alone did not pair the boat.
						pos := wantSyncs[len(wantSyncs)-1].pos
						if err := rider.Move(pos[0], pos[1], pos[2], 0, 0, false); err != nil {
							t.Fatal(err)
						}
						moved = true
					}
				case server.IDPlaySpawnEntity:
					if respawn {
						r := protocol.NewPacketReader(p.Data)
						id, idErr := r.VarInt()
						_, uuidErr := r.UUID()
						kind, kindErr := r.VarInt()
						if idErr != nil || uuidErr != nil || kindErr != nil {
							t.Fatal("malformed destination entity spawn")
						}
						if kind == boatType {
							if !moved || destinationID != 0 {
								t.Fatalf("unexpected boat %d before move or repeated after %d", id, destinationID)
							}
							destinationID = id
						}
					}
				case server.LatestVersion().IDs.PlaySetPassengers:
					if destinationID != 0 {
						if riders, ok := teleportPassengerList(t, p, destinationID); ok {
							paired = riders
						}
					}
				}
				if respawn && syncs == len(wantSyncs) && loadedBatch && !requested {
					if err := rider.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
						t.Fatal(err)
					}
					if err := rider.Command("list"); err != nil {
						t.Fatal(err)
					}
					requested = true
				}
				return moved && destinationID != 0
			}); err != nil {
				t.Fatalf("mounted rider arrival Respawn=%t syncs=%d batch=%t moved=%t boat=%d: %v", respawn, syncs, loadedBatch, moved, destinationID, err)
			}
			if !slices.Equal(paired, mounted) {
				waitTeleportPassengers(t, ctx, rider, destinationID, mounted, nil)
			}
			waitSourceBoatRemoval(t, ctx, watcher, sourceID, sourcePackets)
			movingBorderReply(t, capturePlayCommand(t, watcher,
				"execute unless entity @e[type=minecraft:oak_boat,tag=TeleportBoat,x=6.5,y=-54,z=7.5,distance=..1] run data get entity @s Pos"),
				"commands.data.entity.query")
			if args := movingBorderReply(t, capturePlayCommand(t, rider, "data get entity @s Pos"), "commands.data.entity.query"); len(args) == 2 {
				t.Logf("mounted rider destination Pos %s", playerRotationTextBB(args[1]))
			}
			movingBorderReply(t, capturePlayCommand(t, rider,
				"execute if dimension "+nether+" if entity @s[x=20.5,y=139.5875,z=36.5,distance=..0.000001]"),
				"commands.execute.conditional.pass_count")
			movingBorderReply(t, capturePlayCommand(t, rider,
				"execute if entity @e[type=minecraft:oak_boat,tag=TeleportBoat,x=20.5,y=140,z=36.5,distance=..0.000001]"),
				"commands.execute.conditional.pass_count")
			if got := boatCommandUUID(t, rider, boat); got != originalUUID {
				t.Fatalf("boat UUID %s at destination, want original %s", got, originalUUID)
			}
		})
	}
}

func waitSourceBoatRemoval(t *testing.T, ctx context.Context, watcher *conformance.PlayClient, boatID int32, packets []conformance.Packet) {
	t.Helper()
	removed := func(packet conformance.Packet) bool {
		if packet.ID != server.IDPlayRemoveEntity {
			return false
		}
		r := protocol.NewPacketReader(packet.Data)
		count, err := r.VarInt()
		if err != nil || count < 0 || count > int32(len(packet.Data)) {
			t.Fatalf("invalid source Remove Entities count %d: %v", count, err)
		}
		for range count {
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if id == boatID {
				return true
			}
		}
		return false
	}
	if !slices.ContainsFunc(packets, removed) {
		removeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if _, err := watcher.WaitPacket(removeCtx, removed); err != nil {
			t.Fatalf("source boat %d removal: %v", boatID, err)
		}
	}
	t.Logf("source boat %d removed", boatID)
}

func boatCommandUUID(t *testing.T, client *conformance.PlayClient, boat string) string {
	t.Helper()
	args := movingBorderReply(t, capturePlayCommand(t, client, "data get entity "+boat+" UUID"), "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatalf("unexpected boat UUID receipt %+v", args)
	}
	uuid := playerRotationTextBB(args[1])
	if !strings.HasPrefix(uuid, "[I;") {
		t.Fatalf("unexpected boat UUID %q", uuid)
	}
	return uuid
}

func summonTeleportBoat(t *testing.T, ctx context.Context, watcher *conformance.PlayClient, pos [3]float64) int32 {
	t.Helper()
	var vehicle int32
	found := false
	boatType := mustEType(t, "oak_boat")
	inspect := func(packet conformance.Packet) bool {
		if packet.ID != server.IDPlaySpawnEntity {
			return false
		}
		r := protocol.NewPacketReader(packet.Data)
		id, idErr := r.VarInt()
		_, uuidErr := r.UUID()
		kind, kindErr := r.VarInt()
		if idErr != nil || uuidErr != nil || kindErr != nil {
			t.Fatal("malformed entity spawn")
		}
		if kind == boatType {
			vehicle, found = id, true
		}
		return found
	}
	command := fmt.Sprintf(`summon minecraft:oak_boat %g %g %g {Tags:["TeleportBoat"],NoGravity:1b}`, pos[0], pos[1], pos[2])
	packets := capturePlayCommand(t, watcher, command, server.IDPlaySpawnEntity)
	movingBorderReply(t, packets, "commands.summon.success")
	for _, packet := range packets {
		inspect(packet)
	}
	if !found {
		if _, err := watcher.WaitPacket(ctx, inspect); err != nil {
			t.Fatalf("mount spawn: %v", err)
		}
	}
	return vehicle
}

func waitTeleportPassengers(t *testing.T, ctx context.Context, watcher *conformance.PlayClient, vehicle int32, want, previous []int32) {
	t.Helper()
	watchCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if _, err := watcher.WaitPacket(watchCtx, func(packet conformance.Packet) bool {
		passengers, ok := teleportPassengerList(t, packet, vehicle)
		if !ok {
			return false
		}
		if slices.Equal(passengers, want) {
			t.Logf("vehicle %d passengers %v", vehicle, passengers)
			return true
		}
		// A queued duplicate can repeat the previous pairing before the update.
		if !slices.Equal(passengers, previous) {
			t.Fatalf("vehicle %d passengers %v, want %v", vehicle, passengers, want)
		}
		return false
	}); err != nil {
		t.Fatalf("vehicle %d passengers %v: %v", vehicle, want, err)
	}
}

func teleportPassengerList(t *testing.T, packet conformance.Packet, vehicle int32) ([]int32, bool) {
	t.Helper()
	if packet.ID != server.LatestVersion().IDs.PlaySetPassengers {
		return nil, false
	}
	r := protocol.NewPacketReader(packet.Data)
	id, err := r.VarInt()
	if err != nil {
		t.Fatal(err)
	}
	if id != vehicle {
		return nil, false
	}
	n, err := r.VarInt()
	if err != nil || n < 0 || n > 1 {
		t.Fatalf("vehicle %d unexpected passenger count %d (decode error %v)", id, n, err)
	}
	passengers := make([]int32, n)
	for i := range passengers {
		passengers[i], err = r.VarInt()
		if err != nil {
			t.Fatalf("vehicle %d passenger decode: %v", id, err)
		}
	}
	return passengers, true
}
