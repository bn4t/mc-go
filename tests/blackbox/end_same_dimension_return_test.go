//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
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
			// Match the arrival group with its Health and Experience pair.
			// The center has its own receipt, and periodic Health updates
			// can arrive outside the group.
			var order []string
			for _, name := range result.order {
				switch name {
				case "Center":
					continue
				case "Health":
					if len(order) >= len(wantOrder) || wantOrder[len(order)] != "Health" {
						continue
					}
				}
				order = append(order, name)
			}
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
		if first && saved["PortalCooldown"] != int32(0) {
			t.Errorf("first credits saved PortalCooldown = %#v, want int32(0)", saved["PortalCooldown"])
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
	predicate("if data entity @s {PortalCooldown:0}", "same-end-first-clear")

	d.step(age, 12)
	age += 12
	stageSameEndReturn(t, c, "repeat End stage")
	predicate(stagePredicate+forced+` if data entity @s {seenCredits:1b}`, "same-end-repeat-ready")
	stepIntoExit()
	readReturn("repeat-portal", false)
	// The repeat exit sends no terrain reload. The next portal entry must
	// accept movement on the existing connection without another Player Loaded.
	checkSameDimensionEndCooldown(t, &d, worldDir, age)
}

func stageSameEndReturn(t *testing.T, c *conformance.PlayClient, phase string) {
	t.Helper()
	if err := c.Command("tp @s 101.5 100 0.5 25 -15"); err != nil {
		t.Fatal(err)
	}
	var gotPosition, gotCenter bool
	mixedWait(t, c, func(p conformance.Packet) bool {
		switch p.ID {
		case server.IDPlaySyncPos:
			checkAnchorSync(t, phase, p.Data, [3]float64{101.5, 100, 0.5}, 25, -15)
			gotPosition = true
		case server.IDPlaySetCenterChunk:
			gotCenter = decodeSameEndCenter(t, phase, p.Data) == [2]int32{6, 0}
		}
		return gotPosition && gotCenter
	})
}

func checkSameDimensionEndCooldown(t *testing.T, d *movingBorderDriver, worldDir string, age int64) {
	t.Helper()
	c := d.client
	withoutLevelReset := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayRespawn, server.IDPlayDefaultSpawn:
			t.Fatalf("unexpected level reset packet %#x during cooldown gate", p.ID)
		case server.IDPlayGameEvent:
			if id, _ := readForcedEndGameEvent(t, p); id == 4 {
				t.Fatal("unexpected Win Game during cooldown gate")
			}
		}
	}
	var serial int
	guardedCommand := func(cmd string) []conformance.Packet {
		t.Helper()
		if err := c.Command(cmd); err != nil {
			t.Fatal(err)
		}
		serial++
		fence, cancel := context.WithTimeout(d.ctx, 10*time.Second)
		defer cancel()
		var replies []conformance.Packet
		err := compactSaveFence(fence, c, fmt.Sprintf("same-end-gate-%d", serial), func(p conformance.Packet) {
			withoutLevelReset(p)
			switch p.ID {
			case server.IDPlaySyncPos:
				t.Fatalf("unexpected Sync Position during cooldown gate: %+v", decodeEndCreditsPose(t, p.Data))
			case server.IDPlaySystemChatCB:
				replies = append(replies, p)
			}
		})
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		return replies
	}
	guardedInt := func(cmd, key string) int32 {
		t.Helper()
		args := movingBorderReply(t, guardedCommand(cmd), key)
		if len(args) > 1 {
			if wrapped, ok := args[1].(map[string]any); ok {
				if v, ok := wrapped[""].(int32); ok {
					return v
				}
			}
			if v, err := strconv.ParseInt(playerRotationTextBB(args[1]), 10, 32); err == nil {
				return int32(v)
			}
		}
		t.Fatalf("%s: expected integer receipt, got %#v", cmd, args)
		return 0
	}
	guardedNum := func(cmd string, want func(int32) bool, key string) int32 {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		var last int32
		for time.Now().Before(deadline) {
			last = guardedInt(cmd, key)
			if want(last) {
				return last
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s: condition unsatisfied, last value %d", cmd, last)
		return 0
	}
	guardedPosition := func(pos [3]float64, conditions, token string) {
		t.Helper()
		cmd := fmt.Sprintf("execute if dimension minecraft:the_end if entity @s[x=%g,y=%g,z=%g,distance=..0.01] %s run tellraw @s %q", pos[0], pos[1], pos[2], conditions, token)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			packets := guardedCommand(cmd)
			if slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("missing %s receipt for %s", token, cmd)
	}
	sendMove := func(pos [3]float64) {
		t.Helper()
		if err := c.Move(pos[0], pos[1], pos[2], 41.25, -16.5, true); err != nil {
			t.Fatal(err)
		}
		mixedSend(t, c, server.IDPlayClientTickEndSB, nil)
	}
	const cooldownCmd, cooldownKey = "data get entity @s PortalCooldown", "commands.data.entity.query"
	const frameCmd, frameKey = "scoreboard players get @s EndReturnFrame", "commands.scoreboard.players.get.success"
	zero := func(v int32) bool { return v == 0 }
	guardedNum(cooldownCmd, zero, cooldownKey)
	movingBorderReply(t, guardedCommand("scoreboard objectives add EndReturnFrame minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	// Place the second portal after staging away from its block.
	stageSameEndReturn(t, c, "cooldown stage")
	// The final arrival is in the outer column of this view. Wait for
	// terrain admission before editing its support block.
	movingBorderReply(t, guardedCommand("forceload add 128 0"), "commands.forceload.added.single")
	guardedPosition([3]float64{101.5, 100, 0.5}, "if loaded 112 100 0 if loaded 128 99 0", "same-end-cooldown-terrain")
	for _, cmd := range []string{
		"setblock 112 100 0 minecraft:end_portal",
		"setblock 113 99 0 minecraft:stone",
		"setblock 128 99 0 minecraft:stone",
	} {
		movingBorderReply(t, guardedCommand(cmd), "commands.setblock.success")
	}
	const secondPortal = "if block 112 100 0 minecraft:end_portal"
	guardedPosition([3]float64{101.5, 100, 0.5}, "if block 100 100 0 minecraft:end_portal "+secondPortal, "same-end-gate-ready")
	sendMove([3]float64{100.5, 100, 0.5})
	checkArrival := func(phase string, pos [3]float64, yaw, pitch float32) {
		t.Helper()
		got := mixedWait(t, c, func(p conformance.Packet) bool {
			withoutLevelReset(p)
			return p.ID == server.IDPlaySyncPos
		})
		checkAnchorSync(t, phase, got.Data, pos, yaw, pitch)
	}
	checkArrival("cooldown-entry", [3]float64{112.5, 100.1, 0.5}, 41.25, -16.5)
	before := guardedInt(cooldownCmd, cooldownKey)
	if before <= 0 {
		t.Fatalf("repeat arrival inside the second portal has cooldown %d, want positive", before)
	}
	movingBorderReply(t, guardedCommand("spawnpoint @s 128 100 0 19.25 7.5"), "commands.spawnpoint.success.single")
	const target = `if data entity @s {respawn:{dimension:"minecraft:the_end",pos:[I;128,100,0],yaw:19.25f,pitch:7.5f,forced:1b}}`
	held := [3]float64{112.6, 100.1, 0.5}
	sendMove(held)
	guardedPosition(held, secondPortal+" "+target, "same-end-gate-held")
	start := guardedInt(frameCmd, frameKey)
	// Hold contact long enough that an unrefreshed cooldown would expire.
	end := guardedNum(frameCmd, func(v int32) bool { return v > start+before }, frameKey)
	guardedPosition(held, secondPortal+" "+target, "same-end-gate-still-held")
	after := guardedInt(cooldownCmd, cooldownKey)
	if after <= 0 {
		t.Fatalf("portal cooldown changed from %d to %d during held contact", before, after)
	}
	movingBorderReply(t, guardedCommand("save-all flush"), "commands.save.success")
	saved := readPlayerSaveNBT(t, worldDir, endCreditsProbeName)
	if cooldown, ok := saved["PortalCooldown"].(int32); !ok || cooldown <= 0 {
		t.Fatalf("held contact saved PortalCooldown = %#v, want a positive int32", saved["PortalCooldown"])
	}
	t.Logf("held contact advanced player frames %d to %d with cooldown %d to %d, no transfer and saved int32(%v)", start, end, before, after, saved["PortalCooldown"])

	outside := [3]float64{113.5, 100.1, 0.5}
	sendMove(outside)
	guardedPosition(outside, "if block 113 100 0 minecraft:air "+target, "same-end-gate-left")
	guardedNum(cooldownCmd, zero, cooldownKey)
	guardedPosition(outside, "if data entity @s {PortalCooldown:0} "+target, "same-end-gate-clear")
	sendMove(held)
	landed := [3]float64{128.5, 100.1, 0.5}
	checkArrival("cooldown-expired", landed, 19.25, 7.5)
	guardedPosition(landed, target, "same-end-gate-returned")
	d.expectAge(age)
}

type sameEndReturnPackets struct {
	pose     endCreditsPose
	respawns []respawnFields
	defaults []savedWorldSpawn
	centers  [][2]int32
	order    []string
}

func decodeSameEndCenter(t *testing.T, phase string, body []byte) [2]int32 {
	t.Helper()
	r := protocol.NewPacketReader(body)
	x, xErr := r.VarInt()
	z, zErr := r.VarInt()
	if xErr != nil || zErr != nil || r.Remaining() != 0 {
		t.Fatalf("%s invalid center chunk %x", phase, body)
	}
	return [2]int32{x, z}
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
			appendOrder("Center")
			result.centers = append(result.centers, decodeSameEndCenter(t, phase, p.Data))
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
