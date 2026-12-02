//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestForcedNetherAnchorEndReturnParity(t *testing.T) {
	for _, variant := range []struct {
		name    string
		charges int
		removed bool
	}{
		{name: "charged", charges: 2},
		{name: "zero-charge"},
		{name: "removed", charges: 2, removed: true},
	} {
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
				}, map[string]string{"ops.json": opsJSONFor(effectiveDriverName, effectiveSpyName)}, dir)
				defer stop()
				checkForcedNetherAnchorEndReturn(t, addr, filepath.Join(dir, "world"), variant.charges, variant.removed)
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
				checkForcedNetherAnchorEndReturn(t, addr, dir, variant.charges, variant.removed)
			})
		})
	}
}

func checkForcedNetherAnchorEndReturn(t *testing.T, addr, worldDir string, charges int, removed bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
	defer c.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	age := freezeAnchorHandoff(&d)
	raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{-5, -60, -8}, yaw: -37.5, pitch: 12.25}
	anchorHandoffReply(&d, raw.command(), "commands.setworldspawn.success")
	approach := [3]float64{11.5, 132, 7.5}
	approachRot := [2]float32{176.25, 14.5}
	approachAnchorForHandoff(&d, approach, approachRot)
	anchorHandoffReply(&d, "fill 8 131 3 14 131 9 minecraft:stone", "commands.fill.success")
	anchorHandoffReply(&d, "setblock 11 132 6 minecraft:respawn_anchor[charges=2]", "commands.setblock.success")
	checkLiveAnchorHandoff(&d, 2, false)

	spy := compactSaveOpen(t, ctx, addr, 776, effectiveSpyName)
	defer spy.Close()
	observer := movingBorderDriver{t: t, ctx: ctx, client: spy}
	approachAnchorForHandoff(&observer, [3]float64{8.5, 132, 4.5}, [2]float32{})
	requireAnchorHandoffState(&observer, "anchor-end-observer-ready", "if dimension "+anchorNether+" if entity @s[x=8.5,y=132,z=4.5,distance=..0.01]")

	sounds := make(map[int32]string)
	for _, name := range []string{"ambient", "charge", "deplete", "set_spawn"} {
		id, ok := server.SoundEventID("block.respawn_anchor." + name)
		if !ok {
			t.Fatalf("missing anchor sound registry ID %s", name)
		}
		sounds[id+1] = name
	}
	sound := func(p conformance.Packet) string {
		if p.ID != 0x75 { // clientbound Sound
			return ""
		}
		id, err := protocol.NewPacketReader(p.Data).VarInt()
		if err != nil {
			t.Fatalf("malformed Sound packet %x", p.Data)
		}
		return sounds[id]
	}
	fence := func(client *conformance.PlayClient, token string, collect func(conformance.Packet)) {
		t.Helper()
		fenceCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		if err := compactSaveFence(fenceCtx, client, token, collect); err != nil {
			t.Fatalf("%s: %v", token, err)
		}
	}

	clickAnchorForHandoff(&d)
	checkLiveAnchorHandoff(&d, 2, true)
	var registerSound int
	fence(spy, "anchor-end-registration-sound", func(p conformance.Packet) {
		if checkAnchorSound(t, p, "block.respawn_anchor.set_spawn", [3]float64{11.5, 132.5, 6.5}) {
			registerSound++
		}
	})
	if registerSound != 1 {
		t.Errorf("observer received %d registration sounds, want one", registerSound)
	}
	t.Logf("observer verified %d registration sounds near the anchor", registerSound)

	if charges == 0 {
		anchorHandoffReply(&d, "setblock 11 132 6 minecraft:respawn_anchor[charges=0]", "commands.setblock.success")
	}
	anchorHandoffReply(&d, "spawnpoint @s 11 132 6 41.25 -16.5", "commands.spawnpoint.success.single")
	const forcedRecord = `if data entity @s {respawn:{dimension:"minecraft:the_nether",pos:[I;11,132,6],yaw:41.25f,pitch:-16.5f,forced:1b}}`
	wantRecord := map[string]any{"dimension": anchorNether, "pos": []int32{11, 132, 6}, "yaw": float32(41.25), "pitch": float32(-16.5), "forced": int8(1)}
	anchorState := fmt.Sprintf("respawn_anchor[charges=%d]", charges)
	requireAnchorHandoffState(&d, "forced-anchor-assigned", forcedRecord+" if block 11 132 6 minecraft:"+anchorState)
	if removed {
		anchorHandoffReply(&d, "setblock 11 132 6 minecraft:air", "commands.setblock.success")
		anchorState = "air"
		requireAnchorHandoffState(&d, "forced-anchor-removed", forcedRecord+" if block 11 132 6 minecraft:air if block 11 131 6 minecraft:stone if block 11 133 6 minecraft:air")
	}
	checkSave := func(phase string, pos [3]float64, rotation [2]float32) {
		t.Helper()
		anchorHandoffReply(&d, "save-all flush", "commands.save.success")
		checkSavedWorldSpawn(t, worldDir, raw)
		player := readPlayerSaveNBT(t, worldDir, effectiveDriverName)
		wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{pos[0], pos[1], pos[2]}}
		wantRot := nbt.List{Elem: nbt.TagFloat, Items: []any{rotation[0], rotation[1]}}
		if !reflect.DeepEqual(player["respawn"], wantRecord) || player["Dimension"] != anchorNether ||
			!reflect.DeepEqual(player["Pos"], wantPos) || !reflect.DeepEqual(player["Rotation"], wantRot) {
			t.Errorf("%s save expected Nether pose %v/%v and the typed forced anchor record %+v", phase, pos, rotation, wantRecord)
		}
		region := filepath.Join(world.DimensionDir(worldDir, anchorNether), "region")
		chunk := readSavedChunk(t, region, 0, 0, 0, 256)
		anchor := chunk.blocks[(132*16+6)*16+11]
		if anchor != anchorState {
			t.Errorf("%s saved anchor = %q, want %q", phase, anchor, anchorState)
		}
		t.Logf("%s saved anchor %q, typed respawn=%#v, current dimension=%v pos=%#v rotation=%#v", phase, anchor, player["respawn"], player["Dimension"], player["Pos"], player["Rotation"])
		d.expectAge(age)
	}
	checkSave("registered", approach, approachRot)

	stage := func(build bool) {
		t.Helper()
		if err := c.Command("execute in minecraft:the_end run tp @s 101.5 100 0.5 25 -15"); err != nil {
			t.Fatal(err)
		}
		stageCtx, release := context.WithTimeout(ctx, 40*time.Second)
		defer release()
		p, err := c.WaitPacket(stageCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
		if err != nil {
			t.Fatalf("stage End Respawn: %v", err)
		}
		if got := decodeRespawnBlackbox(t, "stage End", p.Data); got.dim != "minecraft:the_end" {
			t.Fatalf("stage End Respawn %+v", got)
		}
		p, err = c.WaitPacket(stageCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
		if err != nil {
			t.Fatalf("stage End Sync Position: %v", err)
		}
		checkAnchorSync(t, "stage End", p.Data, [3]float64{101.5, 100, 0.5}, 25, -15)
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
			anchorHandoffReply(&d, "setblock 101 99 0 minecraft:stone", "commands.setblock.success")
			anchorHandoffReply(&d, "setblock 100 99 0 minecraft:stone", "commands.setblock.success")
			anchorHandoffReply(&d, "setblock 100 100 0 minecraft:end_portal", "commands.setblock.success")
		}
		requireAnchorHandoffState(&d, "anchor-end-exit-ready", "if dimension minecraft:the_end if entity @s[x=101.5,y=100,z=0.5,distance=..0.01] if block 100 100 0 minecraft:end_portal "+forcedRecord)
		d.expectAge(age)
	}

	wantPose := endCreditsPose{pos: [3]float64{11.5, 132, 5.5}, yaw: math.Float32frombits(0xb6a5cfad)}
	if removed {
		wantPose = endCreditsPose{pos: [3]float64{11.5, 132.1, 6.5}, yaw: 41.25, pitch: -16.5}
	}
	for _, first := range []bool{true, false} {
		phase := "repeat-portal"
		if first {
			phase = "first-credits"
		}
		stage(first)
		if !first {
			requireAnchorHandoffState(&d, "anchor-end-seen-credits", `if data entity @s {seenCredits:1b}`)
		}
		fence(spy, "anchor-end-observer-start-"+phase, nil)
		if err := c.Move(100.5, 100, 0.5, 25, -15, true); err != nil {
			t.Fatal(err)
		}
		if first {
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
		}
		var arrival respawnFields
		var pose endCreditsPose
		var seenPose bool
		var defaults []savedWorldSpawn
		var order, actorSounds, observerSounds []string
		collect := func(p conformance.Packet) {
			if name := sound(p); name != "" {
				actorSounds = append(actorSounds, name)
			}
			switch p.ID {
			case server.IDPlayAbilitiesCB:
				order = append(order, "Abilities")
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
			case server.IDPlayDifficulty:
				order = append(order, "Difficulty")
			case server.IDPlayInitializeBorder:
				order = append(order, "Initialize Border")
			case server.IDPlayGameEvent:
				id, value := readForcedEndGameEvent(t, p)
				if id == 4 {
					t.Fatal("repeat exit emitted Win Game")
				}
				if id == 0 || id == 13 {
					order = append(order, fmt.Sprintf("Game Event %d=%g", id, value))
				}
			}
		}
		mixedWait(t, c, func(p conformance.Packet) bool {
			collect(p)
			return seenPose && arrival.dim != ""
		})
		mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
		live := false
		poseToken := "anchor-end-live-" + phase
		poseCommand := fmt.Sprintf(`execute if dimension %s if entity @s[x=%g,y=%g,z=%g,distance=..0.01] %s run tellraw @s "%s"`, anchorNether, wantPose.pos[0], wantPose.pos[1], wantPose.pos[2], forcedRecord, poseToken)
		if err := c.Command(poseCommand); err != nil {
			t.Fatal(err)
		}
		fence(c, "anchor-end-arrival-"+phase, func(p conformance.Packet) {
			collect(p)
			live = live || compactSaveLiteralToken(p, poseToken)
		})
		anchorUnchanged := false
		chargeToken := "anchor-end-charge-" + phase
		chargeCommand := fmt.Sprintf(`execute if dimension %s if block 11 132 6 minecraft:%s run tellraw @s "%s"`, anchorNether, anchorState, chargeToken)
		if err := spy.Command(chargeCommand); err != nil {
			t.Fatal(err)
		}
		fence(spy, "anchor-end-observer-"+phase, func(p conformance.Packet) {
			if name := sound(p); name != "" {
				observerSounds = append(observerSounds, name)
			}
			anchorUnchanged = anchorUnchanged || compactSaveLiteralToken(p, chargeToken)
		})
		wantOrder := []string{"Respawn", "Difficulty", "Sync Position", "Abilities", "Initialize Border", "Default Spawn", "Game Event 13=0"}
		wantDefaults := []savedWorldSpawn{raw}
		wantMask, wantCooldown := byte(3), int32(10)
		if first {
			wantMask, wantCooldown = 1, 0
			wantOrder = []string{"Abilities", "Respawn", "Sync Position", "Default Spawn", "Difficulty", "Initialize Border", "Default Spawn", "Game Event 13=0"}
			wantDefaults = append(wantDefaults, raw)
		}
		if arrival.dim != anchorNether || arrival.dimType != 3 || arrival.mode != server.GameModeAdventure || !arrival.flat || arrival.deathLoc || arrival.dataKept != wantMask || arrival.cooldown != wantCooldown {
			t.Errorf("%s Respawn=%+v, want Nether Adventure, cooldown %d keep mask %d without death location", phase, arrival, wantCooldown, wantMask)
		}
		if pose != wantPose || !live || !anchorUnchanged || len(actorSounds) != 0 || len(observerSounds) != 0 {
			t.Errorf("%s pose=%+v live pose and forced record=%t anchor unchanged=%t actor anchor sounds=%v observer anchor sounds=%v, want %+v, retained record and quiet %s", phase, pose, live, anchorUnchanged, actorSounds, observerSounds, wantPose, anchorState)
		}
		if !slices.Equal(order, wantOrder) || !slices.Equal(defaults, wantDefaults) {
			t.Errorf("%s selected order=%v and defaults=%+v, want %v and %+v", phase, order, defaults, wantOrder, wantDefaults)
		}
		t.Logf("%s typed Respawn=%+v pose=%+v yaw bits=%08x live pose and forced record=%t anchor=%s unchanged=%t actor anchor sounds=%v observer anchor sounds=%v order=%v defaults=%+v", phase, arrival, pose, math.Float32bits(pose.yaw), live, anchorState, anchorUnchanged, actorSounds, observerSounds, order, defaults)
		checkSave(phase, wantPose.pos, [2]float32{wantPose.yaw, wantPose.pitch})
	}
}
