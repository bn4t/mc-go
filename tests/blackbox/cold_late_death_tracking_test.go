//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestColdLateDeathTrackingParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	ops := map[string]string{"ops.json": opsJSONFor(deathFrameVictim, deathFrameObserver)}
	port := func(t *testing.T) int {
		t.Helper()
		p, ok := freePort()
		if !ok {
			t.Fatal("no loopback port")
		}
		return p
	}
	seedDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port(t), props, ops, seedDir)
	seed := compactSaveOpen(t, ctx, addr, 776, deathFrameVictim)
	d := movingBorderDriver{t: t, ctx: ctx, client: seed}
	spawn := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{8, -60, 4}, yaw: -37.5, pitch: 12.25}
	movingBorderReply(t, d.command("gamerule minecraft:immediate_respawn false"), "commands.gamerule.set")
	movingBorderReply(t, d.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, d.command(spawn.command()), "commands.setworldspawn.success")
	deadPose := endCreditsPose{pos: [3]float64{0.5, -60, 0.5}, yaw: 22.5, pitch: -11.25}
	if err := seed.Command("tp @s 0.5 -60 0.5 22.5 -11.25"); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "source death pose", waitFractionalPlayerPosition(t, seed, deadPose.pos).Data, deadPose.pos, deadPose.yaw, deadPose.pitch)
	if err := seed.Move(0.5, -60, 0.5, 22.5, -11.25, true); err != nil {
		t.Fatal(err)
	}
	waitEffectiveSpawnFrames(t, &d, "official source frames")
	if err := seed.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	death := mixedWait(t, seed, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
	if id, err := protocol.NewPacketReader(death.Data).VarInt(); err != nil || id != seed.EntityID {
		t.Fatalf("source Combat Death id=%d err=%v, want %d", id, err, seed.EntityID)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		args := movingBorderReply(t, d.command("data get entity @s DeathTime"), "commands.data.entity.query")
		if len(args) == 2 && coldDeadShort(t, playerRotationTextBB(args[1])) >= 32 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("official source death clock did not cross 32")
		}
	}
	movingBorderReply(t, d.command("scoreboard objectives remove "+effectiveSpawnFrameObjective), "commands.scoreboard.objectives.remove.success")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official source exited %d:\n%s", code, vanillaLogTailText(seedDir))
	}
	_ = seed.Close()
	source := filepath.Join(seedDir, "world")
	data := readPlayerSaveNBT(t, source, deathFrameVictim)
	logColdDeadSave(t, "stopped official late source", data)
	age, typed := data["DeathTime"].(int16)
	pos, _ := data["Pos"].(nbt.List)
	rotation, _ := data["Rotation"].(nbt.List)
	lastDeath := map[string]any{"dimension": "minecraft:overworld", "pos": []int32{0, -60, 0}}
	if !typed || age < 32 || age > 160 || data["Health"] != float32(0) || data["Dimension"] != "minecraft:overworld" ||
		pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{deadPose.pos[0], deadPose.pos[1], deadPose.pos[2]}) ||
		rotation.Elem != nbt.TagFloat || !slices.Equal(rotation.Items, []any{deadPose.yaw, deadPose.pitch}) || !reflect.DeepEqual(data["LastDeathLocation"], lastDeath) {
		t.Fatal("source is not the typed late dead body at the staged death pose")
	}
	checkSavedWorldSpawn(t, source, spawn)
	body := coldDeadPlayerBytes(t, source, deathFrameVictim)
	if artifact := os.Getenv("MCGO_COLD_LATE_DEATH_ARTIFACT"); artifact != "" {
		if err := os.WriteFile(artifact, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("exact official late dead player bytes=%d SHA-256=%x", len(body), sha256.Sum256(body))
	destination := endCreditsPose{pos: [3]float64{8.5, -60, 4.5}, yaw: spawn.yaw, pitch: spawn.pitch}
	copyInput := func(t *testing.T, target string) {
		t.Helper()
		copyVerifiedNormalColdWorld(t, source, target, "cold late dead input")
		if !bytes.Equal(body, coldDeadPlayerBytes(t, target, deathFrameVictim)) {
			t.Fatal("cold actor input bytes changed")
		}
	}
	for _, row := range []struct {
		name          string
		requestAtJoin bool
	}{
		{name: "retirement-witnessed"},
		{name: "immediate-held-ack", requestAtJoin: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Run("official", func(t *testing.T) {
				dir := t.TempDir()
				copyInput(t, filepath.Join(dir, "world"))
				addr, stop := startVanillaInDir(t, jar, port(t), props, ops, dir)
				defer stop()
				checkColdLateDeathTracking(t, ctx, addr, age, deadPose, destination, row.requestAtJoin)
			})
			t.Run("mc-go", func(t *testing.T) {
				world := filepath.Join(t.TempDir(), "world")
				copyInput(t, world)
				addr := startMcGoCfg(t, port(t), func(s *server.Server) {
					s.WorldDir, s.GameMode = world, server.GameModeAdventure
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.GenerateStructures = false
				})
				checkColdLateDeathTracking(t, ctx, addr, age, deadPose, destination, row.requestAtJoin)
			})
		})
	}
}

func checkColdLateDeathTracking(t *testing.T, ctx context.Context, addr string, savedAge int16, dead, destination endCreditsPose, requestAtJoin bool) {
	t.Helper()
	watcher := compactSaveOpen(t, ctx, addr, 776, deathFrameObserver)
	defer watcher.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: watcher}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	movingBorderReply(t, d.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	if err := watcher.Command("tp @s 2.5 -60 0.5 0 0"); err != nil {
		t.Fatal(err)
	}
	watchPos := [3]float64{2.5, -60, 0.5}
	checkAnchorSync(t, "live watcher pose", waitFractionalPlayerPosition(t, watcher, watchPos).Data, watchPos, 0, 0)
	if err := watcher.Move(2.5, -60, 0.5, 0, 0, true); err != nil {
		t.Fatal(err)
	}
	waitEffectiveSpawnFrames(t, &d, "live watcher ready")
	frozenAge := d.age()
	watcherWire := deathTrackingTrace{role: "watcher", ids: map[int32]string{watcher.EntityID: "watcher"}}
	for _, p := range watcher.InitialPackets() {
		watcherWire.observe(t, "opening watcher", p)
	}

	conn, pr, pw := joinPlayQuietView(t, addr, deathFrameVictim, 2)
	defer conn.Close()
	actor := playSession{conn: conn, pr: pr, pw: pw}
	actorWire := deathTrackingTrace{role: "victim", ids: map[int32]string{watcher.EntityID: "watcher"}}
	var actorID int32
	var actorMetadataSeen, watcherMetadataSeen bool
	var healths []float32
	var poses []endCreditsPose
	var watcherBodyOrder []int32
	var respawns, combatDeaths, heldOpeningBatches int
	capture := func(phase string, match func(protocol.Packet) bool) {
		t.Helper()
		if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Fatal(err)
		}
		for n := 0; n < 20000; n++ {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatalf("%s cold actor read: %v", phase, err)
			}
			switch p.ID {
			case server.IDPlayJoinGame:
				actorID, err = protocol.NewPacketReader(p.Data).Int()
				if err != nil || actorID == 0 || actorID == watcher.EntityID {
					t.Fatalf("%s invalid actor Join Game id=%d err=%v", phase, actorID, err)
				}
				actorWire.ids[actorID] = "victim"
				watcherWire.ids[actorID] = "victim"
				last := [3]int32{0, -60, 0}
				checkLastDeathLocation(t, conformance.Packet{ID: p.ID, Data: p.Data}, &last)
			case server.IDPlaySyncPos:
				id, err := protocol.NewPacketReader(p.Data).VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if !requestAtJoin || len(poses) > 0 {
					appearanceWrite(t, actor, server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id))
				} else {
					t.Logf("held opening teleport ACK id=%d", id)
				}
				poses = append(poses, decodeEndCreditsPose(t, p.Data))
			case server.IDPlayRespawn:
				wantEvent := []deathTrackingPacket{{server.IDPlayEntityEvent, actorID}}
				if !slices.Equal(actorWire.retirement, wantEvent) {
					t.Errorf("owner received Respawn with retirement=%v, want exactly one prior old-body event 60", actorWire.retirement)
				} else {
					t.Log("owner received one old-body event 60 before Respawn")
				}
				respawns++
				for ; heldOpeningBatches > 0; heldOpeningBatches-- {
					answerLiveness(t, actor, protocol.Packet{ID: server.IDPlayChunkBatchDone})
					t.Log("released held opening chunk batch ACK after Respawn")
				}
				if info := decodeRespawnBlackbox(t, phase, p.Data); info.dim != "minecraft:overworld" {
					t.Fatalf("unexpected Respawn %+v", info)
				}
				actorWire.centerSeen, actorWire.centerDelivered = false, false
			case server.IDPlayEntityMetadata:
				if actorID != 0 && !actorMetadataSeen {
					actorMetadataSeen = checkOpeningPlayerMetadataHealth(t, p.Data, actorID, "cold owner", 0)
				}
			case server.IDPlaySetHealth:
				r := protocol.NewPacketReader(p.Data)
				health, healthErr := r.Float()
				food, foodErr := r.VarInt()
				saturation, saturationErr := r.Float()
				if healthErr != nil || foodErr != nil || saturationErr != nil || r.Remaining() != 0 {
					t.Fatalf("%s invalid Set Health %x", phase, p.Data)
				}
				t.Logf("%s Set Health health=%g food=%d saturation=%g raw=%x", phase, health, food, saturation, p.Data)
				healths = append(healths, health)
			case server.IDPlayCombatDeath:
				combatDeaths++
			case server.IDPlayDisconnect:
				t.Fatalf("%s cold actor disconnected: %s", phase, chatTextBlackbox(t, p.Data))
			}
			actorWire.observe(t, phase, conformance.Packet{ID: p.ID, Data: p.Data})
			if requestAtJoin && respawns == 0 && p.ID == server.IDPlayChunkBatchDone {
				heldOpeningBatches++
			} else {
				answerLiveness(t, actor, p)
			}
			if match(p) {
				return
			}
		}
		t.Fatalf("%s cold actor packet limit", phase)
	}
	watchFence := func(phase string) {
		t.Helper()
		if err := watcher.Command("time query gametime"); err != nil {
			t.Fatal(err)
		}
		var clockOK bool
		fctx, stop := context.WithTimeout(ctx, 15*time.Second)
		defer stop()
		if err := compactSaveFence(fctx, watcher, "late-watch-"+phase, func(p conformance.Packet) {
			spawns, retired := watcherWire.peerSpawns, len(watcherWire.retirement)
			watcherWire.observe(t, phase, p)
			if watcherWire.peerSpawns > spawns && watcherWire.peerID == actorID {
				watcherBodyOrder = append(watcherBodyOrder, server.IDPlaySpawnEntity)
			}
			for _, terminal := range watcherWire.retirement[retired:] {
				if terminal.entity == actorID {
					watcherBodyOrder = append(watcherBodyOrder, terminal.packet)
				}
			}
			if p.ID == server.IDPlayEntityMetadata && actorID != 0 && !watcherMetadataSeen {
				watcherMetadataSeen = checkOpeningPlayerMetadataHealth(t, p.Data, actorID, "cold body seen by watcher", 0)
			}
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			if key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok && key == "commands.time.query.gametime" && len(args) == 1 {
				clockOK = args[0] == frozenAge
			}
		}); err != nil {
			t.Fatal(err)
		}
		if !clockOK {
			t.Fatalf("%s watcher did not witness frozen world age %d", phase, frozenAge)
		}
	}
	fence := func(phase string, observe func(conformance.Packet)) {
		t.Helper()
		marker := "late-actor-" + phase
		sendCommand(t, pw, fmt.Sprintf("tellraw @s %q", marker))
		capture(phase, func(p protocol.Packet) bool {
			packet := conformance.Packet{ID: p.ID, Data: p.Data}
			if observe != nil {
				observe(packet)
			}
			return compactSaveLiteralToken(packet, marker)
		})
	}
	query := func(phase, path string) string {
		t.Helper()
		sendCommand(t, pw, "data get entity @s "+path)
		var result string
		fence(phase+"-"+path, func(p conformance.Packet) {
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			if key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok && key == "commands.data.entity.query" && len(args) == 2 {
				result = playerRotationTextBB(args[1])
			}
		})
		if result == "" {
			t.Fatalf("%s %s missing typed data reply", phase, path)
		}
		return result
	}
	state := func(phase string) int16 {
		t.Helper()
		watchFence(phase)
		age := coldDeadShort(t, query(phase, "DeathTime"))
		liveHealth := query(phase, "Health")
		t.Logf("%s live age=%ds health=%s frozen_world_age=%d initial_saved_age=%d victim_pair=%d/%d victim_terminal=%v watcher_pair=%d/%d watcher_terminal=%v Respawns=%d CombatDeaths=%d health_packets=%v",
			phase, age, liveHealth, frozenAge, savedAge, actorWire.peerID, actorWire.peerSpawns, actorWire.retirement,
			watcherWire.peerID, watcherWire.peerSpawns, watcherWire.retirement, respawns, combatDeaths, healths)
		return age
	}

	capture("cold opening", func(p protocol.Packet) bool {
		return actorID != 0 && p.ID == server.IDPlayJoinGame
	})
	retirementEvent := deathTrackingPacket{server.IDPlayEntityEvent, actorID}
	watcherRemoval := deathTrackingPacket{server.IDPlayRemoveEntity, actorID}
	wantWatcherRetirement := []deathTrackingPacket{retirementEvent, watcherRemoval}
	if !requestAtJoin {
		age := state("before-Player-Loaded")
		if respawns != 0 || combatDeaths != 0 || !slices.Equal(poses, []endCreditsPose{dead}) || len(healths) == 0 || healths[0] != 0 {
			t.Fatalf("cold Join did not project the saved dead body: poses=%+v health=%v respawns=%d death=%d", poses, healths, respawns, combatDeaths)
		}
		retirementSent := func() bool {
			return slices.Contains(actorWire.retirement, retirementEvent) && slices.Contains(watcherWire.retirement, retirementEvent) && slices.Contains(watcherWire.retirement, watcherRemoval)
		}
		deadline := time.Now().Add(10 * time.Second)
		for i := 0; age < savedAge+4 || !retirementSent(); i++ {
			if time.Now().After(deadline) {
				t.Fatalf("restored body's retirement/frame receipt missing: saved=%d current=%d terminal=%v/%v", savedAge, age, actorWire.retirement, watcherWire.retirement)
			}
			age = state(fmt.Sprintf("unloaded-witness-%d", i))
		}
		if actorWire.peerSpawns != 0 || !slices.Equal(actorWire.retirement, []deathTrackingPacket{retirementEvent}) {
			t.Errorf("cold dead actor paired with its watcher: spawns=%d retirement=%v, want no spawns and only event 60", actorWire.peerSpawns, actorWire.retirement)
		}
		if watcherWire.peerSpawns != 1 || watcherWire.peerID != 0 || !slices.Equal(watcherWire.retirement, wantWatcherRetirement) {
			t.Fatalf("watcher saw spawns=%d retained peer=%d retirement=%v, want one cold spawn then event 60 and removal", watcherWire.peerSpawns, watcherWire.peerID, watcherWire.retirement)
		}
		t.Logf("one request at witnessed dead age %ds with Player Loaded held", age)
	}
	appearanceWrite(t, actor, server.IDPlayClientStatusSB, []byte{0})
	if requestAtJoin {
		t.Log("sent one respawn request immediately after Join Game with opening ACKs and Player Loaded held")
	}
	capture("replacement center and health", func(protocol.Packet) bool {
		return respawns == 1 && actorWire.centerDelivered && slices.Contains(healths, float32(20))
	})
	checkUnpaired := func(phase string) {
		t.Helper()
		state(phase)
		if actorWire.peerSpawns != 0 || actorWire.peerID != 0 {
			t.Errorf("%s actor received watcher pairing before accepted movement: %d spawn packets for peer %d", phase, actorWire.peerSpawns, actorWire.peerID)
		}
	}
	checkUnpaired("replacement-center-ack")
	if !actorMetadataSeen || !watcherMetadataSeen || len(healths) == 0 || healths[0] != 0 {
		t.Errorf("cold body health metadata witnessed by owner=%t watcher=%t, Set Health=%v", actorMetadataSeen, watcherMetadataSeen, healths)
	}
	appearanceWrite(t, actor, server.IDPlayPlayerLoadedSB, nil)
	checkUnpaired("replacement-Player-Loaded")

	var move protocol.Buffer
	move.Float(15)
	move.Float(0)
	move.Byte(1)
	appearanceWrite(t, actor, server.IDPlayMoveRotSB, move.Bytes())
	deadline := time.Now().Add(10 * time.Second)
	for {
		rotation := strings.ReplaceAll(query("accepted-move", "Rotation"), " ", "")
		if rotation == "[15.0f,0.0f]" || rotation == "[15f,0f]" {
			t.Logf("accepted rotation receipt %s", rotation)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rotation did not become [15f,0f]: %s", rotation)
		}
	}
	state("replacement-accepted-movement")
	if actorWire.peerSpawns != 1 || actorWire.peerID != watcher.EntityID || !slices.Equal(actorWire.retirement, []deathTrackingPacket{retirementEvent}) {
		t.Errorf("movement pairing actor spawns=%d peer=%d retirement=%v, want first watcher spawn after movement", actorWire.peerSpawns, actorWire.peerID, actorWire.retirement)
	}
	if watcherWire.peerSpawns != 2 || watcherWire.peerID != actorID || !slices.Equal(watcherWire.retirement, wantWatcherRetirement) {
		t.Errorf("movement pairing watcher spawns=%d peer=%d retirement=%v, want one replacement following cold retirement", watcherWire.peerSpawns, watcherWire.peerID, watcherWire.retirement)
	}
	wantWatcherOrder := []int32{server.IDPlaySpawnEntity, server.IDPlayEntityEvent, server.IDPlayRemoveEntity, server.IDPlaySpawnEntity}
	if !slices.Equal(watcherBodyOrder, wantWatcherOrder) {
		t.Errorf("watcher actor packet order=%x, want original spawn, event 60, removal, and replacement spawn", watcherBodyOrder)
	} else {
		t.Log("watcher received original spawn, event 60, removal, and replacement spawn")
	}
	if respawns != 1 || combatDeaths != 0 || !slices.Equal(poses, []endCreditsPose{dead, destination}) {
		t.Fatalf("replacement result Respawns=%d CombatDeaths=%d poses=%+v, want one arrival %+v", respawns, combatDeaths, poses, destination)
	}
}
