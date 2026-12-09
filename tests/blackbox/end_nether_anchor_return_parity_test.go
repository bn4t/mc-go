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

func TestNetherAnchorEndReturnParity(t *testing.T) {
	for _, variant := range []struct {
		name        string
		replacement string
	}{
		{name: "charged"},
		{name: "depleted", replacement: "respawn_anchor[charges=0]"},
		{name: "removed", replacement: "air"},
	} {
		t.Run(variant.name, func(t *testing.T) {
			withEffectiveSpawnServers(t, func(t *testing.T, addr, worldDir string, save func() error) {
				checkNetherAnchorEndReturn(t, addr, worldDir, save, variant.replacement)
			})
		})
	}
}

func checkNetherAnchorEndReturn(t *testing.T, addr, worldDir string, save func() error, replacement string) {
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

	clickEndReturnAnchor(&d, 48)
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

	wantRecord := map[string]any{"dimension": anchorNether, "pos": []int32{11, 132, 6}, "yaw": float32(0), "pitch": float32(0)}
	checkSave := func(phase, dim string, pos [3]float64, rotation [2]float32, block string, retained bool) {
		t.Helper()
		if save == nil {
			anchorHandoffReply(&d, "save-all flush", "commands.save.success")
		} else if err := save(); err != nil {
			t.Fatalf("%s SaveWorld: %v", phase, err)
		}
		checkSavedWorldSpawn(t, worldDir, raw)
		player := readPlayerSaveNBT(t, worldDir, effectiveDriverName)
		wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{pos[0], pos[1], pos[2]}}
		wantRot := nbt.List{Elem: nbt.TagFloat, Items: []any{rotation[0], rotation[1]}}
		point, present := player["respawn"]
		if present != retained || retained && !reflect.DeepEqual(point, wantRecord) {
			t.Errorf("%s saved respawn=%#v present=%t, want retained=%t and exact typed record if present", phase, point, present, retained)
		}
		if player["Dimension"] != dim || !reflect.DeepEqual(player["Pos"], wantPos) || !reflect.DeepEqual(player["Rotation"], wantRot) {
			t.Errorf("%s save expected %s pose %v/%v", phase, dim, pos, rotation)
		}
		region := filepath.Join(world.DimensionDir(worldDir, anchorNether), "region")
		chunk := readSavedChunk(t, region, 0, 0, 0, 256)
		anchor := chunk.blocks[(132*16+6)*16+11]
		if anchor != block {
			t.Errorf("%s saved anchor = %q, want %q", phase, anchor, block)
		}
		t.Logf("%s saved anchor %q, typed respawn=%#v, current dimension=%v pos=%#v rotation=%#v", phase, anchor, player["respawn"], player["Dimension"], player["Pos"], player["Rotation"])
		d.expectAge(age)
	}
	block := "respawn_anchor[charges=2]"
	checkSave("registered", anchorNether, approach, approachRot, block, true)
	unavailable := replacement != ""
	const recordMatch = `if data entity @s {respawn:{dimension:"minecraft:the_nether",pos:[I;11,132,6],yaw:0.0f,pitch:0.0f}} unless data entity @s respawn.forced`
	replaceAnchor := func(label string) {
		t.Helper()
		anchorHandoffReply(&d, "setblock 11 132 6 minecraft:"+replacement, "commands.setblock.success")
		requireAnchorHandoffState(&d, "anchor-end-replaced-"+label, recordMatch+" if block 11 132 6 minecraft:"+replacement+" if block 11 131 6 minecraft:stone")
		checkSave("replaced-before-"+label, anchorNether, approach, approachRot, replacement, true)
	}
	if unavailable {
		block = replacement
		replaceAnchor("first-credits")
	}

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
		requireAnchorHandoffState(&d, "anchor-end-exit-ready", "if dimension minecraft:the_end if entity @s[x=101.5,y=100,z=0.5,distance=..0.01] if block 100 100 0 minecraft:end_portal "+recordMatch)
		d.expectAge(age)
	}

	wantPose := endCreditsPose{pos: [3]float64{11.5, 132, 5.5}, yaw: math.Float32frombits(0xb6a5cfad)}
	wantDim, wantDimType := anchorNether, int32(3)
	if unavailable {
		wantPose = endCreditsPose{pos: [3]float64{-4.5, -60, -7.5}, yaw: raw.yaw, pitch: raw.pitch}
		wantDim, wantDimType = raw.dimension, 0
	}
	var returnDim string
	for _, first := range []bool{true, false} {
		phase := "repeat-portal"
		if first {
			phase = "first-credits"
		}
		if unavailable && !first {
			if returnDim == anchorNether {
				if err := c.Command("tp @s 11.5 132 7.5 176.25 14.5"); err != nil {
					t.Fatal(err)
				}
				p := mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
				checkAnchorSync(t, "repeat anchor approach", p.Data, approach, approachRot[0], approachRot[1])
			} else {
				approachAnchorForHandoff(&d, approach, approachRot)
			}
			anchorHandoffReply(&d, "setblock 11 132 6 minecraft:respawn_anchor[charges=2]", "commands.setblock.success")
			clickEndReturnAnchor(&d, 49)
			checkLiveAnchorHandoff(&d, 2, true)
			replaceAnchor(phase)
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
		poseCommand := fmt.Sprintf(`execute if dimension %s if entity @s[x=%g,y=%g,z=%g,distance=..0.01] run tellraw @s "%s"`, wantDim, wantPose.pos[0], wantPose.pos[1], wantPose.pos[2], poseToken)
		if err := c.Command(poseCommand); err != nil {
			t.Fatal(err)
		}
		fence(c, "anchor-end-arrival-"+phase, func(p conformance.Packet) {
			collect(p)
			live = live || compactSaveLiteralToken(p, poseToken)
		})
		blockMatched := false
		blockToken := "anchor-end-block-" + phase
		blockCommand := fmt.Sprintf(`execute if dimension %s if block 11 132 6 minecraft:%s run tellraw @s "%s"`, anchorNether, block, blockToken)
		if err := spy.Command(blockCommand); err != nil {
			t.Fatal(err)
		}
		fence(spy, "anchor-end-observer-"+phase, func(p conformance.Packet) {
			if name := sound(p); name != "" {
				observerSounds = append(observerSounds, name)
			}
			blockMatched = blockMatched || compactSaveLiteralToken(p, blockToken)
		})
		wantOrder := []string{"Respawn", "Difficulty", "Sync Position", "Abilities", "Initialize Border", "Default Spawn", "Game Event 13=0"}
		wantDefaults := []savedWorldSpawn{raw}
		wantMask, wantCooldown := byte(3), int32(10)
		if first {
			wantMask, wantCooldown = 1, 0
			wantOrder = []string{"Abilities", "Respawn", "Sync Position", "Default Spawn", "Difficulty", "Initialize Border", "Default Spawn", "Game Event 13=0"}
			wantDefaults = append(wantDefaults, raw)
		}
		if unavailable {
			missingIndex := 0
			if first {
				missingIndex = 1
			}
			wantOrder = slices.Insert(wantOrder, missingIndex, "Game Event 0=0")
		}
		if arrival.dim != wantDim || arrival.dimType != wantDimType || arrival.mode != server.GameModeAdventure || !arrival.flat || arrival.deathLoc || arrival.dataKept != wantMask || arrival.cooldown != wantCooldown {
			t.Errorf("%s Respawn=%+v, want %s Adventure, cooldown %d keep mask %d without death location", phase, arrival, wantDim, wantCooldown, wantMask)
		}
		if pose != wantPose || !live || !blockMatched || len(actorSounds) != 0 || len(observerSounds) != 0 {
			t.Errorf("%s pose=%+v live=%t block %q matched=%t actor anchor sounds=%v observer anchor sounds=%v, want %+v, exact position, unchanged block and quiet", phase, pose, live, block, blockMatched, actorSounds, observerSounds, wantPose)
		}
		if !slices.Equal(order, wantOrder) || !slices.Equal(defaults, wantDefaults) {
			t.Errorf("%s selected order=%v and defaults=%+v, want %v and %+v", phase, order, defaults, wantOrder, wantDefaults)
		}
		retained := !unavailable || !first
		pointCondition := recordMatch
		if !retained {
			pointCondition = "unless data entity @s respawn"
		}
		pointToken := "anchor-end-record-" + phase
		packets := d.command("execute " + pointCondition + ` run tellraw @s "` + pointToken + `"`)
		pointMatched := slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, pointToken) })
		if !pointMatched {
			t.Errorf("%s live record is inconsistent with %s", phase, pointCondition)
		}
		t.Logf("%s typed Respawn=%+v pose=%+v yaw bits=%08x live=%t block %q matched=%t actor anchor sounds=%v observer anchor sounds=%v order=%v defaults=%+v live record receipt=%t", phase, arrival, pose, math.Float32bits(pose.yaw), live, block, blockMatched, actorSounds, observerSounds, order, defaults, pointMatched)
		checkSave(phase, wantDim, wantPose.pos, [2]float32{wantPose.yaw, wantPose.pitch}, block, retained)
		returnDim = arrival.dim
	}
}

func clickEndReturnAnchor(d *movingBorderDriver, sequence int32) {
	d.t.Helper()
	requireAnchorHandoffState(d, "anchor-end-empty-hand", "unless data entity @s Inventory[0]")
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(11, 132, 6)
	use.VarInt(1)
	use.Float(0.5)
	use.Float(1)
	use.Float(0.5)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(sequence)
	mixedSend(d.t, d.client, server.IDPlayUseItemOnSB, use.Bytes())
	mixedWait(d.t, d.client, func(p conformance.Packet) bool {
		if p.ID != server.IDPlayBlockChangedAck {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		got, err := r.VarInt()
		return err == nil && got == sequence && r.Remaining() == 0
	})
	d.t.Logf("actual anchor click ACK %d", sequence)
}
