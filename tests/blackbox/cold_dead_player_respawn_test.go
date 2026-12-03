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
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const coldDeadActor, coldLivingActor = "DeadRejoin", "LivingRejoin"

func TestColdDeadPlayerRespawnParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{
		"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
	}
	ops := map[string]string{"ops.json": opsJSONFor(coldDeadActor, coldLivingActor)}
	port, ok := freePort()
	if !ok {
		t.Skip("loopback unavailable")
	}
	seedDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, props, ops, seedDir)
	seed := compactSaveOpen(t, ctx, addr, 776, coldDeadActor)
	defer seed.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: seed}
	movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	spawn := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{8, -60, 4}, yaw: -37.5, pitch: 12.25}
	movingBorderReply(t, d.command(spawn.command()), "commands.setworldspawn.success")
	deathPos := [3]float64{0.5, -60, 0.5}
	if err := seed.Command("tp @s 0.5 -60 0.5 22.5 -11.25"); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "source death pose", waitFractionalPlayerPosition(t, seed, deathPos).Data, deathPos, 22.5, -11.25)
	requireAnchorHandoffState(&d, "cold-dead-source", "if dimension minecraft:overworld if entity @s[x=0.5,y=-60,z=0.5,distance=..0.01]")
	living := compactSaveOpen(t, ctx, addr, 776, coldLivingActor)
	defer living.Close()
	livingPos := [3]float64{2.5, -60, 0.5}
	if err := living.Command("tp @s 2.5 -60 0.5 12.5 -7.75"); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "living source pose", waitFractionalPlayerPosition(t, living, livingPos).Data, livingPos, 12.5, -7.75)
	livingDriver := movingBorderDriver{t: t, ctx: ctx, client: living}
	movingBorderReply(t, livingDriver.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	waitEffectiveSpawnFrames(t, &livingDriver, "official living control")
	const damageReady = "ColdDamageReady"
	movingBorderReply(t, livingDriver.command("scoreboard objectives add "+damageReady+" dummy"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, livingDriver.command("scoreboard players operation @s "+damageReady+" = @s "+effectiveSpawnFrameObjective), "commands.scoreboard.players.operation.success.single")
	movingBorderReply(t, livingDriver.command("scoreboard players add @s "+damageReady+" 65"), "commands.scoreboard.players.add.success.single")
	deadline := time.Now().Add(10 * time.Second)
	for !fractionalAbsorptionStateMatches(&livingDriver, "if score @s "+effectiveSpawnFrameObjective+" >= @s "+damageReady) {
		if time.Now().After(deadline) {
			t.Fatal("official living control did not reach the damage-ready player frame")
		}
		time.Sleep(10 * time.Millisecond)
	}
	damage := livingDriver.command("damage @s 5.25 minecraft:generic")
	for _, p := range damage {
		if key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok {
			t.Logf("official living damage reply %s %v", key, args)
		}
	}
	movingBorderReply(t, damage, "commands.damage.success")
	if err := seed.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	death := mixedWait(t, seed, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
	eid, err := protocol.NewPacketReader(death.Data).VarInt()
	if err != nil || eid != seed.EntityID {
		t.Fatalf("source Combat Death entity %d, error %v, want %d", eid, err, seed.EntityID)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		args := movingBorderReply(t, d.command("data get entity @s DeathTime"), "commands.data.entity.query")
		if len(args) == 2 && coldDeadShort(t, playerRotationTextBB(args[1])) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("official death source did not publish a positive death counter")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Console shutdown saves the dead body while the actor stays connected.
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official source exited %d:\n%s", code, vanillaLogTailText(seedDir))
	}
	source := filepath.Join(seedDir, "world")
	saved := readPlayerSaveNBT(t, source, coldDeadActor)
	logColdDeadSave(t, "stopped official source", saved)
	wantDeath := map[string]any{"dimension": "minecraft:overworld", "pos": []int32{0, -60, 0}}
	loc, _ := saved["Pos"].(nbt.List)
	deathTime, typed := saved["DeathTime"].(int16)
	if saved["Health"] != float32(0) || saved["Dimension"] != "minecraft:overworld" || !reflect.DeepEqual(saved["LastDeathLocation"], wantDeath) ||
		!typed || deathTime <= 0 || loc.Elem != nbt.TagDouble || !slices.Equal(loc.Items, []any{deathPos[0], deathPos[1], deathPos[2]}) {
		t.Fatal("stopped official player file does not hold the measured death at the staged pose")
	}
	checkSavedWorldSpawn(t, source, spawn)
	livingSaved := readPlayerSaveNBT(t, source, coldLivingActor)
	logColdDeadSave(t, "stopped official living control", livingSaved)
	if livingSaved["Health"] != float32(14.75) || livingSaved["DeathTime"] != int16(0) {
		t.Fatal("stopped official control requires Health TagFloat 14.75 and DeathTime TagShort zero")
	}
	deadAt := [3]int32{0, -60, 0}
	deadPose := endCreditsPose{pos: deathPos, yaw: 22.5, pitch: -11.25}
	alivePose := endCreditsPose{pos: livingPos, yaw: 12.5, pitch: -7.75}
	respawnPose := endCreditsPose{pos: [3]float64{8.5, -60, 4.5}, yaw: spawn.yaw, pitch: spawn.pitch}
	check := func(t *testing.T, addr, world string) {
		t.Helper()
		t.Run("dead", func(t *testing.T) {
			checkColdSavedPlayer(t, addr, world, coldDeadActor, 0, deathTime, deadPose, respawnPose, &deadAt)
		})
		t.Run("living", func(t *testing.T) {
			checkColdSavedPlayer(t, addr, world, coldLivingActor, 14.75, 0, alivePose, alivePose, nil)
		})
	}

	t.Run("vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		world := filepath.Join(dir, "world")
		copyColdDeadWorld(t, source, world)
		addr, stop := startVanillaInDir(t, jar, port, props, ops, dir)
		defer stop()
		check(t, addr, world)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		world := filepath.Join(t.TempDir(), "world")
		copyColdDeadWorld(t, source, world)
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.WorldDir = world
			s.GameMode = server.GameModeAdventure
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.GenerateStructures = false
		})
		check(t, addr, world)
	})
}

func TestGoWrittenColdDeadPlayerRespawnParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	source := filepath.Join(t.TempDir(), "world")
	s, addr, stop := nativeSavePublicServer(t, source)
	actor := compactSaveOpen(t, ctx, addr, 776, coldDeadActor)
	defer actor.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: actor}
	spawn := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{8, -60, 4}, yaw: -37.5, pitch: 12.25}
	for _, command := range [][2]string{
		{"tick freeze", "commands.tick.status.frozen"},
		{"defaultgamemode adventure", "commands.defaultgamemode.success"},
		{"gamemode adventure @s", "commands.gamemode.success.self"},
		{spawn.command(), "commands.setworldspawn.success"},
		{"scoreboard objectives add " + effectiveSpawnFrameObjective + " minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success"},
	} {
		movingBorderReply(t, d.command(command[0]), command[1])
	}
	deadAt := [3]int32{4, -60, -4}
	pose := endCreditsPose{pos: [3]float64{4.5, -60, -3.5}, yaw: 22.5, pitch: -11.25}
	if err := actor.Command("tp @s 4.5 -60 -3.5 22.5 -11.25"); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "Go death pose", waitFractionalPlayerPosition(t, actor, pose.pos).Data, pose.pos, pose.yaw, pose.pitch)
	waitEffectiveSpawnFrames(t, &d, "Go actor admitted")
	if err := actor.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	death := mixedWait(t, actor, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
	eid, err := protocol.NewPacketReader(death.Data).VarInt()
	if err != nil || eid != actor.EntityID {
		t.Fatalf("Go Combat Death entity %d, error %v, want %d", eid, err, actor.EntityID)
	}
	waitEffectiveSpawnFrames(t, &d, "Go dead body")
	ageArgs := movingBorderReply(t, d.command("data get entity @s DeathTime"), "commands.data.entity.query")
	if len(ageArgs) != 2 {
		t.Fatalf("Go live DeathTime query returned %#v", ageArgs)
	}
	liveAge := coldDeadShort(t, playerRotationTextBB(ageArgs[1]))
	if liveAge <= 0 {
		t.Fatalf("Go live dead age = %d, want positive", liveAge)
	}
	t.Logf("Go Combat Death entity %d, live age %ds", eid, liveAge)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}

	saved := readPlayerSaveNBT(t, source, coldDeadActor)
	logColdDeadSave(t, "completed Go source", saved)
	age, typed := saved["DeathTime"].(int16)
	position, _ := saved["Pos"].(nbt.List)
	rotation, _ := saved["Rotation"].(nbt.List)
	lastDeath := map[string]any{"dimension": "minecraft:overworld", "pos": deadAt[:]}
	if !typed || age < liveAge || saved["Health"] != float32(0) ||
		saved["Dimension"] != "minecraft:overworld" || saved["playerGameType"] != int32(server.GameModeAdventure) ||
		!reflect.DeepEqual(saved["LastDeathLocation"], lastDeath) ||
		position.Elem != nbt.TagDouble || !slices.Equal(position.Items, []any{pose.pos[0], pose.pos[1], pose.pos[2]}) ||
		rotation.Elem != nbt.TagFloat || !slices.Equal(rotation.Items, []any{pose.yaw, pose.pitch}) {
		t.Fatalf("completed Go save lacks the dead body at %+v with age at least %d", pose, liveAge)
	}

	// Copy the completed save before disconnect or shutdown writes a new cut.
	officialDir := t.TempDir()
	world := filepath.Join(officialDir, "world")
	copyTree(t, source, world)
	body := coldDeadPlayerBytes(t, world, coldDeadActor)
	if !bytes.Equal(body, coldDeadPlayerBytes(t, source, coldDeadActor)) {
		t.Fatal("copied Go player file differs from the completed write")
	}
	t.Logf("exact Go-written dead player input SHA-256 %x", sha256.Sum256(body))
	checkSavedWorldSpawn(t, world, spawn)
	if err := actor.Close(); err != nil {
		t.Fatal(err)
	}
	stop()

	port, ok := freePort()
	if !ok {
		t.Fatal("no loopback port for official readback")
	}
	props := map[string]string{
		"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
	}
	ops := map[string]string{"ops.json": opsJSONFor(coldDeadActor)}
	addr, stopOfficial := startVanillaInDir(t, jar, port, props, ops, officialDir)
	defer stopOfficial()
	respawn := endCreditsPose{pos: [3]float64{8.5, -60, 4.5}, yaw: spawn.yaw, pitch: spawn.pitch}
	checkColdSavedPlayer(t, addr, world, coldDeadActor, 0, age, pose, respawn, &deadAt)
}

func coldDeadPlayerBytes(t *testing.T, world, name string) []byte {
	t.Helper()
	id := server.DashUUID(server.OfflineUUID(name))
	body, err := os.ReadFile(filepath.Join(world, "players", "data", id+".dat"))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func copyColdDeadWorld(t *testing.T, source, dest string) {
	t.Helper()
	copyTree(t, source, dest)
	for _, name := range []string{coldDeadActor, coldLivingActor} {
		actual := coldDeadPlayerBytes(t, dest, name)
		if !bytes.Equal(actual, coldDeadPlayerBytes(t, source, name)) {
			t.Fatalf("cold %s player file differs from the stopped official input", name)
		}
		t.Logf("exact cold %s player file SHA-256 %x", name, sha256.Sum256(actual))
	}
}

func logColdDeadSave(t *testing.T, phase string, saved map[string]any) {
	t.Helper()
	t.Logf("%s Health=%T(%v) DeathTime=%T(%v) Dimension=%v Pos=%#v LastDeathLocation=%#v",
		phase, saved["Health"], saved["Health"], saved["DeathTime"], saved["DeathTime"], saved["Dimension"], saved["Pos"], saved["LastDeathLocation"])
}

func coldDeadShort(t *testing.T, value string) int16 {
	t.Helper()
	text, typed := strings.CutSuffix(value, "s")
	parsed, err := strconv.ParseInt(text, 10, 16)
	if !typed || err != nil {
		t.Fatalf("live DeathTime = %q, want a signed short", value)
	}
	return int16(parsed)
}

func checkOpeningPlayerMetadataHealth(t *testing.T, body []byte, playerID int32, label string, want float32) bool {
	t.Helper()
	r := bytes.NewReader(body)
	eid, err := protocol.ReadVarInt(r)
	if err != nil {
		t.Fatalf("%s Entity Metadata %x has invalid entity ID: %v", label, body, err)
	}
	if eid != playerID {
		return false
	}
	metadata, err := readCompatMetadata(r)
	if err != nil {
		t.Fatalf("%s Entity Metadata %x: %v", label, body, err)
	}
	health, typed := metadata[9].(float32)
	t.Logf("%s first Entity Metadata entity=%d health=%T(%v) raw=%x", label, eid, metadata[9], metadata[9], body)
	if !typed || health != want {
		t.Errorf("%s first Entity Metadata health=%T(%v), want Float %g", label, metadata[9], metadata[9], want)
	}
	return true
}

func checkColdSavedPlayer(t *testing.T, addr, worldDir, name string, initialHealth float32, initialDeathTime int16, initial, destination endCreditsPose, lastDeath *[3]int32) {
	t.Helper()
	conn, pr, pw := joinPlayQuietView(t, addr, name, 2)
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
		t.Fatal(err)
	}
	client := playSession{conn: conn, pr: pr, pw: pw}
	var actorID int32
	var openingMetadataSeen bool
	var poses []endCreditsPose
	var healths []float32
	respawns := 0
	capture := func(phase string, stop func(protocol.Packet) bool) {
		t.Helper()
		readUntil(t, phase, client, func(p protocol.Packet) bool {
			switch p.ID {
			case server.IDPlayJoinGame:
				var err error
				actorID, err = protocol.NewPacketReader(p.Data).Int()
				if err != nil || actorID == 0 {
					t.Fatalf("%s invalid Join Game entity %d, error %v", phase, actorID, err)
				}
				checkLastDeathLocation(t, conformance.Packet{ID: p.ID, Data: p.Data}, lastDeath)
			case server.IDPlayCombatDeath:
				t.Errorf("%s emitted Combat Death after the cold join", phase)
			case server.IDPlayEntityMetadata:
				if actorID != 0 && !openingMetadataSeen {
					openingMetadataSeen = checkOpeningPlayerMetadataHealth(t, p.Data, actorID, "cold owner", initialHealth)
				}
			case server.IDPlaySetHealth:
				health := decodeFractionalPlayerHealth(t, conformance.Packet{ID: p.ID, Data: p.Data})
				if len(healths) == 0 {
					t.Logf("cold owner opening Set Health health=%g raw=%x", health, p.Data)
				}
				healths = append(healths, health)
			case server.IDPlayRespawn:
				respawns++
				info := decodeRespawnBlackbox(t, phase, p.Data)
				t.Logf("%s Respawn=%+v data=%x", phase, info, p.Data)
				if info.dim != "minecraft:overworld" || info.dimType != 0 || info.mode != server.GameModeAdventure || !info.flat || info.cooldown != 0 || info.dataKept != 0 {
					t.Errorf("%s unexpected Respawn %+v", phase, info)
				}
				checkLastDeathLocation(t, conformance.Packet{ID: p.ID, Data: p.Data}, lastDeath)
			case server.IDPlaySyncPos:
				id, err := protocol.NewPacketReader(p.Data).VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if err := pw.WritePacket(server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id)); err != nil {
					t.Fatal(err)
				}
				poses = append(poses, decodeEndCreditsPose(t, p.Data))
			case server.IDPlayDisconnect:
				t.Fatalf("%s disconnected: %s", phase, chatTextBlackbox(t, p.Data))
			}
			return stop(p)
		})
	}
	fence := func(phase string, observe func(protocol.Packet)) {
		t.Helper()
		marker := "cold-body-" + phase
		sendCommand(t, pw, "tellraw @s "+strconv.Quote(marker))
		capture(phase, func(p protocol.Packet) bool {
			if compactSaveLiteralToken(conformance.Packet{ID: p.ID, Data: p.Data}, marker) {
				return true
			}
			if observe != nil {
				observe(p)
			}
			return false
		})
	}
	query := func(phase, path string) string {
		t.Helper()
		sendCommand(t, pw, "data get entity @s "+path)
		value := ""
		fence(phase+"-"+path, func(p protocol.Packet) {
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if ok && key == "commands.data.entity.query" && len(args) == 2 {
				value = playerRotationTextBB(args[1])
			}
		})
		if value == "" {
			t.Fatalf("%s live %s had no query receipt before the command fence", phase, path)
		}
		return value
	}
	checkLive := func(phase string, want float32, pose endCreditsPose) {
		t.Helper()
		value := query(phase, "Health")
		text, typed := strings.CutSuffix(value, "f")
		health, err := strconv.ParseFloat(text, 32)
		if !typed || err != nil || float32(health) != want {
			t.Errorf("%s live Health=%q, want %g as a float", phase, value, want)
		}
		deathTime := coldDeadShort(t, query(phase, "DeathTime"))
		if want == 0 && deathTime < max(1, initialDeathTime) || want > 0 && deathTime != 0 {
			t.Errorf("%s live Health=%g and DeathTime=%d do not describe the expected body", phase, want, deathTime)
		}
		pos := query(phase, "Pos")
		text, open := strings.CutPrefix(pos, "[")
		text, close := strings.CutSuffix(text, "]")
		coords := strings.Split(text, ",")
		if !open || !close || len(coords) != len(pose.pos) {
			t.Fatalf("%s invalid live Pos = %q", phase, pos)
		}
		for i, c := range coords {
			text, typed := strings.CutSuffix(strings.TrimSpace(c), "d")
			coord, err := strconv.ParseFloat(text, 64)
			if !typed || err != nil || coord != pose.pos[i] {
				t.Errorf("%s live Pos = %q, want %v as doubles", phase, pos, pose.pos)
				break
			}
		}
		t.Logf("%s live Health=%q, DeathTime=%d, Pos=%q", phase, value, deathTime, pos)
	}
	checkSave := func(phase string, want float32, pose endCreditsPose) {
		t.Helper()
		sendCommand(t, pw, "save-all flush")
		flushed := false
		fence(phase+"-saved", func(p protocol.Packet) {
			if p.ID == server.IDPlaySystemChatCB {
				key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
				flushed = flushed || (ok && key == "commands.save.success")
			}
		})
		if !flushed {
			t.Fatal("missing completed save-all flush receipt")
		}
		saved := readPlayerSaveNBT(t, worldDir, name)
		logColdDeadSave(t, phase+" flushed", saved)
		age, typed := saved["DeathTime"].(int16)
		pos, _ := saved["Pos"].(nbt.List)
		if saved["Health"] != want || !typed || want == 0 && age < max(1, initialDeathTime) || want > 0 && age != 0 ||
			saved["Dimension"] != "minecraft:overworld" || pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{pose.pos[0], pose.pos[1], pose.pos[2]}) {
			t.Errorf("%s completed save did not describe the expected body", phase)
		}
		var expected any
		if lastDeath != nil {
			expected = map[string]any{"dimension": "minecraft:overworld", "pos": lastDeath[:]}
		}
		if !reflect.DeepEqual(saved["LastDeathLocation"], expected) {
			t.Errorf("%s saved last death = %#v, want %#v", phase, saved["LastDeathLocation"], expected)
		}
	}

	capture("opening", func(p protocol.Packet) bool { return p.ID == server.IDPlayJoinGame })
	fence("opening", nil)
	if !openingMetadataSeen {
		t.Error("cold owner had no opening Entity Metadata")
	}
	if respawns != 0 || !slices.Equal(poses, []endCreditsPose{initial}) || len(healths) == 0 || healths[0] != initialHealth {
		t.Errorf("opening Respawns=%d positions=%+v health=%v, want saved body %+v with health %g", respawns, poses, healths, initial, initialHealth)
	}
	if err := pw.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
	checkLive("before-request", initialHealth, initial)
	if initialHealth == 0 {
		checkSave("before-request", initialHealth, initial)
	}
	updates := len(healths)
	if err := pw.WritePacket(server.IDPlayClientStatusSB, []byte{0}); err != nil {
		t.Fatal(err)
	}
	wantHealth := initialHealth
	if initialHealth == 0 {
		wantHealth = 20
		// A command reply can precede the arrival packets. One action must
		// produce the arrival, with the deadline used only to bound liveness.
		if err := conn.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Fatal(err)
		}
		capture("waiting for dead-body respawn", func(protocol.Packet) bool {
			return respawns > 0 && len(poses) > 1 && slices.Contains(healths[updates:], wantHealth)
		})
		if err := conn.SetReadDeadline(time.Now().Add(60 * time.Second)); err != nil {
			t.Fatal(err)
		}
	} else {
		fence("after-request", nil)
	}
	checkLive("after-request", wantHealth, destination)
	checkSave("after-request", wantHealth, destination)
	if initialHealth == 0 {
		t.Logf("dead-body arrival Respawns=%d positions=%+v new health=%v", respawns, poses, healths[updates:])
		if respawns != 1 || !slices.Equal(poses, []endCreditsPose{initial, destination}) || !slices.Contains(healths[updates:], wantHealth) {
			t.Errorf("dead-body request Respawns=%d positions=%+v new health=%v, want one arrival %+v with health 20", respawns, poses, healths[updates:], destination)
		}
	} else if respawns != 0 || !slices.Equal(poses, []endCreditsPose{initial}) {
		t.Errorf("living-body request Respawns=%d positions=%+v, want the original body", respawns, poses)
	}
}
