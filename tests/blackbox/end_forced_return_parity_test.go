//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestConfiguredForcedEndReturnParity(t *testing.T) {
	for _, variant := range []struct {
		name    string
		blocked bool
	}{{"valid", false}, {"blocked-head", true}} {
		t.Run(variant.name, func(t *testing.T) {
			t.Run("vanilla", func(t *testing.T) {
				jar := blackboxJar(t)
				port, ok := freePort()
				if !ok {
					t.Skip("loopback unavailable")
				}
				dir := t.TempDir()
				addr, stop := startVanillaInDir(t, jar, port, map[string]string{
					"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
				}, map[string]string{"ops.json": opsJSONFor(endCreditsProbeName)}, dir)
				defer stop()
				measureForcedEndReturn(t, addr, filepath.Join(dir, "world"), variant.blocked)
			})
			t.Run("mc-go", func(t *testing.T) {
				port, ok := freePort()
				if !ok {
					t.Skip("loopback unavailable")
				}
				dir := t.TempDir()
				addr := startMcGoCfg(t, port, func(s *server.Server) {
					s.WorldDir = dir
					s.GameMode = server.GameModeAdventure
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.GenerateStructures = false
				})
				measureForcedEndReturn(t, addr, dir, variant.blocked)
			})
		})
	}
}

func measureForcedEndReturn(t *testing.T, addr, worldDir string, blocked bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, endCreditsProbeName)
	defer c.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	command := func(cmd, key string) {
		t.Helper()
		movingBorderReply(t, d.command(cmd), key)
	}
	match := func(token, condition string) bool {
		packets := d.command("execute " + condition + ` run tellraw @s "` + token + `"`)
		return slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) })
	}
	require := func(token, condition string) {
		t.Helper()
		if !match(token, condition) {
			t.Fatalf("missing %s receipt for %s", token, condition)
		}
	}
	command("tick freeze", "commands.tick.status.frozen")
	age := d.age()
	command("forceload add -5 -8", "commands.forceload.added.single")
	command("tp @s -4.5 -60 -7.5", "commands.teleport.success.location.single")
	command("setblock -5 -49 -8 minecraft:stone", "commands.setblock.success")
	command("worldborder center -4.25 -7.75", "commands.worldborder.center.success")
	command("worldborder set 24", "commands.worldborder.set.immediate")
	raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{20, -60, 19}, yaw: -37.5, pitch: 12.25}
	effective := raw
	effective.pos = [3]int32{-5, -48, -8}
	command(raw.command(), "commands.setworldspawn.success")
	if blocked {
		command("setblock 2 -59 1 minecraft:stone", "commands.setblock.success")
	}
	const commonTerrain = "if entity @s[gamemode=adventure] if block -5 -49 -8 minecraft:stone if block -5 -48 -8 minecraft:air if block -5 -47 -8 minecraft:air if block 2 -61 1 minecraft:grass_block if block 2 -60 1 minecraft:air"
	head := "minecraft:air"
	if blocked {
		head = "minecraft:stone"
	}
	require("forced-end-terrain", commonTerrain+" if block 2 -59 1 "+head+" unless data entity @s respawn")
	const recordMatch = `if data entity @s {respawn:{dimension:"minecraft:overworld",pos:[I;2,-60,1],yaw:41.25f,pitch:-16.5f,forced:1b}}`
	wantRecord := map[string]any{"dimension": raw.dimension, "pos": []int32{2, -60, 1}, "yaw": float32(41.25), "pitch": float32(-16.5), "forced": int8(1)}
	assign := func() {
		command("spawnpoint @s 2 -60 1 41.25 -16.5", "commands.spawnpoint.success.single")
		require("forced-end-assigned", recordMatch)
	}
	checkSave := func(phase string, retain bool) {
		t.Helper()
		condition := "unless data entity @s respawn"
		if retain {
			condition = recordMatch
		}
		live := match("forced-end-record-"+phase, condition)
		command("save-all flush", "commands.save.success")
		got, present := readPlayerSaveNBT(t, worldDir, endCreditsProbeName)["respawn"]
		if !live || retain && !reflect.DeepEqual(got, wantRecord) || !retain && present {
			t.Errorf("%s live record receipt=%t, disk respawn=%#v present=%t, want retain=%t and exact typed record if present", phase, live, got, present, retain)
		}
		checkSavedWorldSpawn(t, worldDir, raw)
		d.expectAge(age)
		t.Logf("%s fixed age %d live record receipt=%t typed respawn=%#v present=%t raw Data.spawn=%+v", phase, age, live, got, present, raw)
	}
	assign()
	checkSave("pre-credits", true)

	stage := func(build bool) {
		t.Helper()
		if err := c.Command("execute in minecraft:the_end run tp @s 101.5 100 0.5 25 -15"); err != nil {
			t.Fatal(err)
		}
		stageCtx, done := context.WithTimeout(ctx, 40*time.Second)
		defer done()
		p, err := c.WaitPacket(stageCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
		if err != nil {
			t.Fatalf("stage End Respawn: %v", err)
		}
		if f := decodeRespawnBlackbox(t, "stage End", p.Data); f.dim != "minecraft:the_end" {
			t.Fatalf("stage End Respawn = %+v", f)
		}
		p, err = c.WaitPacket(stageCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
		if err != nil {
			t.Fatalf("stage End position: %v", err)
		}
		if pose := decodeEndCreditsPose(t, p.Data); pose.pos != ([3]float64{101.5, 100, 0.5}) {
			t.Fatalf("stage End pose = %+v", pose)
		}
		var center bool
		if _, err := c.WaitPacket(stageCtx, func(p conformance.Packet) bool {
			switch p.ID {
			case server.IDPlayChunkData:
				r := protocol.NewPacketReader(p.Data)
				x, xErr := r.Int()
				z, zErr := r.Int()
				center = center || xErr == nil && zErr == nil && x == 6 && z == 0
			case server.IDPlayChunkBatchDone:
				return center
			}
			return false
		}); err != nil {
			t.Fatalf("stage End center column and batch: %v", err)
		}
		mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
		if build {
			command("setblock 101 99 0 minecraft:stone", "commands.setblock.success")
			command("setblock 100 99 0 minecraft:stone", "commands.setblock.success")
			command("setblock 100 100 0 minecraft:end_portal", "commands.setblock.success")
		}
		require("forced-end-exit-ready", "if dimension minecraft:the_end if entity @s[x=101.5,y=100,z=0.5,distance=..0.01] if block 100 100 0 minecraft:end_portal "+recordMatch)
		d.expectAge(age)
	}
	stepIntoExit := func() {
		t.Helper()
		if err := c.Move(100.5, 100, 0.5, 25, -15, true); err != nil {
			t.Fatal(err)
		}
	}
	wantPose := endCreditsPose{pos: [3]float64{2.5, -59.9, 1.5}, yaw: 41.25, pitch: -16.5}
	if blocked {
		wantPose = endCreditsPose{pos: [3]float64{-4.5, -48, -7.5}, yaw: raw.yaw, pitch: raw.pitch}
	}
	readReturn := func(phase string, first bool) {
		t.Helper()
		var order []string
		var defaults []savedWorldSpawn
		var arrival respawnFields
		var pose endCreditsPose
		var seenPose bool
		collect := func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayRespawn:
				order = append(order, "Respawn")
				arrival = decodeRespawnBlackbox(t, phase, p.Data)
			case server.IDPlaySyncPos:
				order = append(order, "Sync Position")
				pose = decodeEndCreditsPose(t, p.Data)
				seenPose = true
			case server.IDPlayDefaultSpawn:
				order = append(order, "Default Spawn")
				defaults = append(defaults, decodeEffectiveSpawnPacket(t, p))
			case server.IDPlayGameEvent:
				id, value := readForcedEndGameEvent(t, p)
				if id == 0 || id == 4 || id == 13 {
					order = append(order, fmt.Sprintf("Game Event %d=%g", id, value))
				}
			}
		}
		mixedWait(t, c, func(p conformance.Packet) bool {
			collect(p)
			return seenPose && arrival.dim != ""
		})
		mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
		fenceCtx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		if err := compactSaveFence(fenceCtx, c, "forced-end-return-complete-"+phase, collect); err != nil {
			t.Fatal(err)
		}
		wantOrder := []string{"Respawn", "Sync Position", "Default Spawn"}
		wantDefaults := []savedWorldSpawn{effective}
		var wantData byte = 3
		var wantCooldown int32 = 10
		if first {
			wantData, wantCooldown = 1, 0
			wantOrder = append(wantOrder, "Default Spawn")
			wantDefaults = append(wantDefaults, effective)
		}
		if blocked {
			wantOrder = append([]string{"Game Event 0=0"}, wantOrder...)
		}
		wantOrder = append(wantOrder, "Game Event 13=0")
		if !slices.Equal(order, wantOrder) || !slices.Equal(defaults, wantDefaults) {
			t.Errorf("%s order %v defaults %+v, want %v %+v", phase, order, defaults, wantOrder, wantDefaults)
		}
		if arrival.dim != raw.dimension || arrival.mode != server.GameModeAdventure || !arrival.flat || arrival.deathLoc || arrival.dataKept != wantData || arrival.cooldown != wantCooldown {
			t.Errorf("%s Respawn %+v, want Adventure Overworld, keep mask %d, cooldown %d, no death location", phase, arrival, wantData, wantCooldown)
		}
		live := match("forced-end-pose-"+phase, fmt.Sprintf("if dimension %s if entity @s[x=%g,y=%g,z=%g,distance=..0.01]", raw.dimension, wantPose.pos[0], wantPose.pos[1], wantPose.pos[2]))
		if pose != wantPose || !live {
			t.Errorf("%s pose %+v live=%t, want %+v", phase, pose, live, wantPose)
		}
		d.expectAge(age)
		t.Logf("%s Respawn %+v, absolute pose %+v live=%t, order %v, effective Default Spawn records %+v", phase, arrival, pose, live, order, defaults)
	}

	stage(true)
	stepIntoExit()
	credits := mixedWait(t, c, func(p conformance.Packet) bool {
		if p.ID == server.IDPlayRespawn {
			t.Fatal("Respawn before Win Game")
		}
		return p.ID == server.IDPlayGameEvent && len(p.Data) != 0 && p.Data[0] == 4
	})
	if id, value := readForcedEndGameEvent(t, credits); id != 4 || value != 0 {
		t.Fatalf("Win Game = %d/%g, want 4/0", id, value)
	}
	t.Log("Win Game 4/0 received before Client Command 0")
	mixedSend(t, c, server.IDPlayClientStatusSB, []byte{0})
	readReturn("first-credits", true)
	checkSave("first-credits", !blocked)

	if blocked {
		assign()
		checkSave("repeat-reassigned", true)
	}
	stage(false)
	require("forced-end-credits-seen", `if data entity @s {seenCredits:1b}`)
	stepIntoExit()
	readReturn("repeat-portal", false)
	checkSave("repeat-portal", true)
}

func readForcedEndGameEvent(t *testing.T, p conformance.Packet) (byte, float32) {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	id, idErr := r.Byte()
	value, valueErr := r.Float()
	if idErr != nil || valueErr != nil || r.Remaining() != 0 {
		t.Fatalf("malformed Game Event %x", p.Data)
	}
	return id, value
}
