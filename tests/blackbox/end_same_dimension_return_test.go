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
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSameDimensionEndReturnParity(t *testing.T) {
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
		checkSameDimensionEndReturn(t, addr, filepath.Join(dir, "world"))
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
		checkSameDimensionEndReturn(t, addr, dir)
	})
}

func checkSameDimensionEndReturn(t *testing.T, addr, worldDir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, endCreditsProbeName)
	defer c.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	command := func(cmd, key string) {
		t.Helper()
		movingBorderReply(t, d.command(cmd), key)
	}
	predicate := func(conditions, token string) {
		t.Helper()
		packets := d.command("execute " + conditions + ` run tellraw @s "` + token + `"`)
		if !slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
			t.Fatalf("missing %s receipt for %s", token, conditions)
		}
	}

	command("tick freeze", "commands.tick.status.frozen")
	age := d.age()
	command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
	raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{20, -60, 19}, yaw: -37.5, pitch: 12.25}
	command(raw.command(), "commands.setworldspawn.success")
	const stagingCommand = "tp @s 101.5 100 0.5 25 -15"
	stagePos := [3]float64{101.5, 100, 0.5}
	if err := c.Command("execute in minecraft:the_end run " + stagingCommand); err != nil {
		t.Fatal(err)
	}
	stageRespawn := mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	if arrived := decodeRespawnBlackbox(t, "first End stage", stageRespawn.Data); arrived.dim != "minecraft:the_end" {
		t.Fatalf("first End stage returned %+v", arrived)
	}
	checkAnchorSync(t, "first End stage", waitFractionalPlayerPosition(t, c, stagePos).Data, stagePos, 25, -15)
	var centerReady bool
	mixedWait(t, c, func(p conformance.Packet) bool {
		if p.ID == server.IDPlayChunkData {
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.Int()
			z, zErr := r.Int()
			centerReady = centerReady || xErr == nil && zErr == nil && x == 6 && z == 0
		}
		return p.ID == server.IDPlayChunkBatchDone && centerReady
	})
	mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
	command("setblock 101 99 0 minecraft:stone", "commands.setblock.success")
	command("setblock 100 99 0 minecraft:stone", "commands.setblock.success")
	command("setblock 100 100 0 minecraft:end_portal", "commands.setblock.success")
	command("setblock 112 99 0 minecraft:stone", "commands.setblock.success")
	command("spawnpoint @s 112 100 0 41.25 -16.5", "commands.spawnpoint.success.single")
	const forced = `if data entity @s {respawn:{dimension:"minecraft:the_end",pos:[I;112,100,0],yaw:41.25f,pitch:-16.5f,forced:1b}}`
	wantRecord := map[string]any{
		"dimension": "minecraft:the_end", "pos": []int32{112, 100, 0},
		"yaw": float32(41.25), "pitch": float32(-16.5), "forced": int8(1),
	}
	const stagePredicate = "if dimension minecraft:the_end if entity @s[x=101.5,y=100,z=0.5,distance=..0.01] if block 100 100 0 minecraft:end_portal if block 112 99 0 minecraft:stone if block 112 100 0 minecraft:air if block 112 101 0 minecraft:air "
	predicate(stagePredicate+forced, "same-end-exit-ready")
	d.expectAge(age)
	stepIntoExit := func() {
		t.Helper()
		if err := c.Move(100.5, 100, 0.5, 25, -15, true); err != nil {
			t.Fatal(err)
		}
	}

	readReturn := func(phase string, first bool) {
		t.Helper()
		result := readSameEndReturnPackets(t, ctx, c, phase)
		t.Logf("%s pose=%+v Respawn=%+v Default Spawn=%+v centers=%v order=%v", phase, result.pose, result.respawns, result.defaults, result.centers, result.order)
		wantPose := endCreditsPose{pos: [3]float64{112.5, 100.1, 0.5}, yaw: 41.25, pitch: -16.5}
		if result.pose != wantPose || !slices.Equal(result.centers, [][2]int32{{7, 0}}) {
			t.Errorf("%s arrival pose %+v centers %v, want %+v and [7 0]", phase, result.pose, result.centers, wantPose)
		}
		if first {
			wantOrder := []string{"Abilities", "Respawn", "Sync Position", "Default Spawn", "Difficulty", "Experience", "Initialize Border", "Default Spawn", "Game Event 13=0", "Ticking State", "Ticking Step", "Health", "Experience"}
			// The center has its own receipt, independent of the state group.
			order := slices.DeleteFunc(slices.Clone(result.order), func(name string) bool { return name == "Center" })
			if !slices.Equal(order, wantOrder) || !slices.Equal(result.defaults, []savedWorldSpawn{raw, raw}) {
				t.Errorf("%s order %v and defaults %v, want %v and two copies of %+v", phase, order, result.defaults, wantOrder, raw)
			}
			if len(result.respawns) != 1 {
				t.Errorf("%s Respawn packets = %+v, want one", phase, result.respawns)
			} else if arrival := result.respawns[0]; arrival.dim != "minecraft:the_end" || arrival.dimType != 2 || arrival.dataKept != 1 || arrival.cooldown != 0 || arrival.mode != server.GameModeAdventure || !arrival.flat || arrival.deathLoc {
				t.Errorf("%s unexpected Respawn fields %+v", phase, arrival)
			}
		} else if !slices.Equal(result.order, []string{"Sync Position", "Center"}) || len(result.respawns) != 0 || len(result.defaults) != 0 {
			t.Errorf("%s order %v, want only Sync Position and Center", phase, result.order)
		}
		x, y, z := wantPose.pos[0], wantPose.pos[1], wantPose.pos[2]
		predicate(fmt.Sprintf("if dimension minecraft:the_end if entity @s[x=%g,y=%g,z=%g,distance=..0.01] ", x, y, z)+forced, "same-end-live-"+phase)
		command("save-all flush", "commands.save.success")
		saved := readPlayerSaveNBT(t, worldDir, endCreditsProbeName)
		t.Logf("%s saved Dimension=%s Pos=%#v Rotation=%#v respawn=%#v seenCredits=%#v PortalCooldown=%#v", phase, saved["Dimension"], saved["Pos"], saved["Rotation"], saved["respawn"], saved["seenCredits"], saved["PortalCooldown"])
		if saved["Dimension"] != "minecraft:the_end" || saved["seenCredits"] != int8(1) || !reflect.DeepEqual(saved["respawn"], wantRecord) {
			t.Errorf("%s saved dimension, forced point or credits flag differs", phase)
		}
		wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{x, y, z}}
		wantRot := nbt.List{Elem: nbt.TagFloat, Items: []any{wantPose.yaw, wantPose.pitch}}
		if !reflect.DeepEqual(saved["Pos"], wantPos) || !reflect.DeepEqual(saved["Rotation"], wantRot) {
			t.Errorf("%s save does not match received position %v and angles %v", phase, wantPos, wantRot)
		}
		checkSavedWorldSpawn(t, worldDir, raw)
		d.expectAge(age)
	}

	stepIntoExit()
	credits := mixedWait(t, c, func(p conformance.Packet) bool {
		if p.ID == server.IDPlayRespawn {
			t.Fatal("Respawn before Win Game")
		}
		return p.ID == server.IDPlayGameEvent && len(p.Data) > 0 && p.Data[0] == 4
	})
	if id, value := readForcedEndGameEvent(t, credits); id != 4 || value != 0 {
		t.Fatalf("Win Game = %d/%g, want 4/0", id, value)
	}
	mixedSend(t, c, server.IDPlayClientStatusSB, []byte{0})
	readReturn("first-credits", true)

	d.step(age, 12)
	age += 12
	if err := c.Command(stagingCommand); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "repeat End stage", waitFractionalPlayerPosition(t, c, stagePos).Data, stagePos, 25, -15)
	predicate(stagePredicate+forced+` if data entity @s {seenCredits:1b}`, "same-end-repeat-ready")
	stepIntoExit()
	readReturn("repeat-portal", false)
}

type sameEndReturnPackets struct {
	pose     endCreditsPose
	respawns []respawnFields
	defaults []savedWorldSpawn
	centers  [][2]int32
	order    []string
}

func readSameEndReturnPackets(t *testing.T, ctx context.Context, c *conformance.PlayClient, phase string) sameEndReturnPackets {
	t.Helper()
	var result sameEndReturnPackets
	appendOrder := func(name string) { result.order = append(result.order, name) }
	collect := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayRespawn:
			appendOrder("Respawn")
			result.respawns = append(result.respawns, decodeRespawnBlackbox(t, phase, p.Data))
		case server.IDPlaySyncPos:
			appendOrder("Sync Position")
			result.pose = decodeEndCreditsPose(t, p.Data)
		case server.IDPlayAbilitiesCB:
			appendOrder("Abilities")
		case server.IDPlayDifficulty:
			appendOrder("Difficulty")
		case server.IDPlaySetExperience:
			appendOrder("Experience")
		case server.IDPlaySetHealth:
			appendOrder("Health")
		case server.IDPlayDefaultSpawn:
			appendOrder("Default Spawn")
			result.defaults = append(result.defaults, decodeEffectiveSpawnPacket(t, p))
		case server.IDPlayInitializeBorder:
			appendOrder("Initialize Border")
		case server.IDPlayTickingState:
			appendOrder("Ticking State")
		case server.IDPlayTickingStep:
			appendOrder("Ticking Step")
		case server.IDPlayGameEvent:
			event, value := readForcedEndGameEvent(t, p)
			appendOrder(fmt.Sprintf("Game Event %d=%g", event, value))
		case server.IDPlaySetCenterChunk:
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.VarInt()
			z, zErr := r.VarInt()
			if xErr != nil || zErr != nil || r.Remaining() != 0 {
				t.Fatalf("%s invalid center chunk %x", phase, p.Data)
			}
			appendOrder("Center")
			result.centers = append(result.centers, [2]int32{x, z})
		}
	}
	mixedWait(t, c, func(p conformance.Packet) bool {
		collect(p)
		return p.ID == server.IDPlaySyncPos
	})
	if len(result.respawns) > 0 {
		mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
	}
	if len(result.centers) == 0 {
		mixedWait(t, c, func(p conformance.Packet) bool {
			collect(p)
			return len(result.centers) != 0
		})
	}
	fence, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := compactSaveFence(fence, c, "same-end-return-"+phase, collect); err != nil {
		t.Fatal(err)
	}
	return result
}
