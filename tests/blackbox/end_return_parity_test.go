//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const endCreditsProbeName = "EndReturnSpawn"

func TestWorldEffectiveEndReturnParity(t *testing.T) {
	jar := blackboxJar(t)
	t.Run("vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		addr, stop := startVanillaInDir(t, jar, port, map[string]string{
			"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
		}, map[string]string{"ops.json": opsJSONFor(endCreditsProbeName)}, dir)
		defer stop()
		checkEndReturnParity(t, addr, filepath.Join(dir, "world"))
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
		checkEndReturnParity(t, addr, dir)
	})
}

func checkEndReturnParity(t *testing.T, addr, worldDir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := compactSaveOpen(t, ctx, addr, 776, endCreditsProbeName)
	defer client.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: client}
	command := func(cmd, key string) {
		t.Helper()
		packets := d.command(cmd)
		var reported []string
		for _, p := range packets {
			if p.ID == server.IDPlaySystemChatCB {
				if response, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok {
					reported = append(reported, response)
				}
			}
		}
		if !slices.Contains(reported, key) {
			t.Fatalf("command %q returned %v, want %q", cmd, reported, key)
		}
	}
	predicate := func(condition, token string) {
		t.Helper()
		for _, p := range d.command("execute " + condition + ` run tellraw @s "` + token + `"`) {
			if compactSaveLiteralToken(p, token) {
				return
			}
		}
		t.Fatalf("missing predicate receipt for %s", condition)
	}
	command("tick freeze", "commands.tick.status.frozen")
	age := d.age()
	command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
	command("forceload add -5 -8", "commands.forceload.added.single")
	command("tp @s -4.5 -60 -7.5", "commands.teleport.success.location.single")
	command("setblock -5 -49 -8 minecraft:stone", "commands.setblock.success")
	command("worldborder center -4.25 -7.75", "commands.worldborder.center.success")
	command("worldborder set 24", "commands.worldborder.set.immediate")
	raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{20, -60, 19}, yaw: -37.5, pitch: 12.25}
	effective := raw
	effective.pos = [3]int32{-5, -48, -8}
	command(raw.command(), "commands.setworldspawn.success")
	predicate("if entity @s[gamemode=adventure] unless data entity @s respawn if block -5 -49 -8 minecraft:stone if block -5 -48 -8 minecraft:air if block -5 -47 -8 minecraft:air if block 20 -61 19 minecraft:grass_block if block 20 -60 19 minecraft:air", "end-return-bedless-terrain")
	command("save-all flush", "commands.save.success")
	checkSavedWorldSpawn(t, worldDir, raw)
	d.expectAge(age)
	t.Logf("frozen age %d, level.dat raw spawn %+v, border center=(-4.25,-7.75) diameter=24", age, raw)

	// Stage the player beside an artificial End exit. This isolates the return
	// from Overworld portal creation and the generated End arrival platform.
	stage := func(build bool) {
		t.Helper()
		if err := client.Command("execute in minecraft:the_end run tp @s 101.5 100 0.5 25 -15"); err != nil {
			t.Fatal(err)
		}
		stageCtx, stopStage := context.WithTimeout(ctx, 40*time.Second)
		defer stopStage()
		p, err := client.WaitPacket(stageCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
		if err != nil {
			t.Fatal(err)
		}
		if f := decodeRespawnBlackbox(t, "stage End", p.Data); f.dim != "minecraft:the_end" {
			t.Fatalf("stage End Respawn = %+v", f)
		}
		p, err = client.WaitPacket(stageCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
		if err != nil {
			t.Fatal(err)
		}
		if pose := decodeEndCreditsPose(t, p.Data); pose.pos != ([3]float64{101.5, 100, 0.5}) {
			t.Fatalf("stage End pose = %+v", pose)
		}
		if _, err := client.WaitPacket(stageCtx, func(p conformance.Packet) bool {
			if p.ID != server.IDPlayChunkData {
				return false
			}
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.Int()
			z, zErr := r.Int()
			return xErr == nil && zErr == nil && x == 6 && z == 0
		}); err != nil {
			t.Fatalf("stage End center chunk: %v", err)
		}
		mixedSend(t, client, server.IDPlayPlayerLoadedSB, nil)
		if build {
			command("setblock 101 99 0 minecraft:stone", "commands.setblock.success")
			command("setblock 100 99 0 minecraft:stone", "commands.setblock.success")
			command("setblock 100 100 0 minecraft:end_portal", "commands.setblock.success")
		}
		predicate("if dimension minecraft:the_end if entity @s[x=101.5,y=100,z=0.5,distance=..0.01] if block 100 100 0 minecraft:end_portal", "end-return-exit-ready")
		d.expectAge(age)
	}
	stage(true)
	command("give @s minecraft:diamond 2", "commands.give.success.single")
	if err := client.Command("experience add @s 19 points"); err != nil {
		t.Fatal(err)
	}
	initialXP := decodeDeathXPSync(t, mixedWait(t, client, func(p conformance.Packet) bool {
		return p.ID == server.IDPlaySetExperience && decodeDeathXPSync(t, p).total > 0
	}))
	if want := (deathXPSync{progress: 0.27272722, level: 2, total: 19}); initialXP != want {
		t.Fatalf("pre-return experience = %+v, want %+v", initialXP, want)
	}
	if err := client.Command("damage @s 5 minecraft:generic"); err != nil {
		t.Fatal(err)
	}
	var damaged bool
	damageHealth := decodeEndReturnHealth(t, mixedWait(t, client, func(p conformance.Packet) bool {
		if p.ID == server.IDPlaySystemChatCB {
			key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			damaged = damaged || ok && key == "commands.damage.success"
		}
		return damaged && p.ID == server.IDPlaySetHealth
	}))
	if damageHealth.health <= 0 || damageHealth.health >= 20 {
		t.Fatalf("post-damage state %+v, want living player with health below 20", damageHealth)
	}
	healthCondition := fmt.Sprintf(`if data entity @s {Health:%.8ff}`, damageHealth.health)
	const inventoryCondition = `if data entity @s {Inventory:[{Slot:0b,id:"minecraft:diamond",count:2}]}`
	const experienceCondition = `if data entity @s {XpTotal:19,XpLevel:2,XpP:0.27272722f}`
	predicate(healthCondition, "end-return-before-health")
	predicate(inventoryCondition, "end-return-before-inventory")
	predicate(experienceCondition, "end-return-before-experience")
	t.Logf("before credits: Set Health %+v, inventory slot 0 diamond count 2, typed experience %+v", damageHealth, initialXP)
	if err := client.Move(100.5, 100, 0.5, 25, -15, true); err != nil {
		t.Fatal(err)
	}
	credits := mixedWait(t, client, func(p conformance.Packet) bool {
		if p.ID == server.IDPlayRespawn {
			t.Fatal("Respawn before End credits")
		}
		return p.ID == server.IDPlayGameEvent && len(p.Data) > 0 && p.Data[0] == 4
	})
	r := protocol.NewPacketReader(credits.Data)
	event, eventErr := r.Byte()
	value, valueErr := r.Float()
	if eventErr != nil || valueErr != nil || r.Remaining() != 0 || event != 4 || value != 0 {
		t.Fatalf("Win Game body = %x, want event 4 and value 0", credits.Data)
	}
	t.Logf("Win Game receipt %x, sending Client Command action 0", credits.Data)
	mixedSend(t, client, server.IDPlayClientStatusSB, []byte{0})

	var order []string
	var presented []savedWorldSpawn
	var arrival respawnFields
	var pose endCreditsPose
	var clocks []worldClockPacketBB
	var xp []deathXPSync
	var health []endReturnHealth
	var stateOrder []string
	var levelEvents []int32
	var seenPose bool
	var repeat bool
	collect := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayAbilitiesCB:
			order = append(order, "Abilities")
		case server.IDPlayRespawn:
			order = append(order, "Respawn")
			arrival = decodeRespawnBlackbox(t, "End credits return", p.Data)
		case server.IDPlaySyncPos:
			order = append(order, "Sync Position")
			pose = decodeEndCreditsPose(t, p.Data)
			seenPose = true
		case server.IDPlayDefaultSpawn:
			order = append(order, "Default Spawn")
			presented = append(presented, decodeEffectiveSpawnPacket(t, p))
		case server.IDPlayDifficulty:
			order = append(order, "Difficulty")
		case server.IDPlaySetExperience:
			xp = append(xp, decodeDeathXPSync(t, p))
			stateOrder = append(stateOrder, "Set Experience")
			if !repeat && len(presented) < 2 {
				order = append(order, "Experience")
			}
		case server.IDPlaySetHealth:
			health = append(health, decodeEndReturnHealth(t, p))
			stateOrder = append(stateOrder, "Set Health")
		case server.IDPlayLevelEvent:
			id, err := protocol.NewPacketReader(p.Data).Int()
			if err != nil {
				t.Fatalf("malformed Level Event %x", p.Data)
			}
			levelEvents = append(levelEvents, id)
		case server.IDPlayInitializeBorder:
			order = append(order, "Initialize Border")
		case server.IDPlayUpdateTime:
			packet := worldClockPacketsBB(t, []string{fmt.Sprintf("%#x:%s", p.ID, p.Data)})[0]
			if len(packet.rows) > 0 {
				order = append(order, "Update Time")
				clocks = append(clocks, packet)
			}
		case server.IDPlayGameEvent:
			reader := protocol.NewPacketReader(p.Data)
			id, idErr := reader.Byte()
			value, valueErr := reader.Float()
			if idErr != nil || valueErr != nil || reader.Remaining() != 0 {
				t.Fatalf("malformed return Game Event %x", p.Data)
			}
			if repeat && id == 4 {
				t.Fatal("second End exit emitted Win Game")
			}
			order = append(order, fmt.Sprintf("Game Event %d=%g", id, value))
		case server.IDPlayTickingState:
			order = append(order, "Ticking State")
		case server.IDPlayTickingStep:
			order = append(order, "Ticking Step")
		}
	}
	readReturn := func(phase string) (live, healthy, inventory, experience bool) {
		t.Helper()
		mixedWait(t, client, func(p conformance.Packet) bool {
			collect(p)
			return seenPose && arrival.dim != ""
		})
		mixedSend(t, client, server.IDPlayPlayerLoadedSB, nil)
		if err := compactSaveFence(ctx, client, "end-return-complete-"+phase, collect); err != nil {
			t.Fatal(err)
		}
		check := func(condition, token string) bool {
			t.Helper()
			if err := client.Command("execute " + condition + ` run tellraw @s "` + token + `"`); err != nil {
				t.Fatal(err)
			}
			var matched bool
			if err := compactSaveFence(ctx, client, token+"-fence", func(p conformance.Packet) {
				collect(p)
				matched = matched || compactSaveLiteralToken(p, token)
			}); err != nil {
				t.Fatal(err)
			}
			return matched
		}
		live = check("if dimension minecraft:overworld if entity @s[x=-4.5,y=-48,z=-7.5,distance=..0.01]", "end-return-centered-"+phase)
		healthy = check(healthCondition, "end-return-health-"+phase)
		inventory = check(inventoryCondition, "end-return-inventory-"+phase)
		experience = check(experienceCondition, "end-return-experience-"+phase)
		if !live {
			for _, p := range d.command("data get entity @s Pos") {
				if key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok {
					t.Logf("post-load entity position query %s %+v", key, args)
				}
			}
		}
		if !healthy {
			for _, p := range d.command("data get entity @s Health") {
				if key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok {
					t.Logf("%s health query %s %+v", phase, key, args)
				}
			}
		}
		d.expectAge(age)
		t.Logf("%s Respawn %+v, Sync Position %+v, Default Spawn %+v, clocks %+v, position=%t", phase, arrival, pose, presented, clocks, live)
		t.Logf("%s selected order %v, state packet order %v, experience %+v, Set Health %+v, health_preserved=%t, inventory_preserved=%t, experience_preserved=%t, Level Event IDs %v", phase, order, stateOrder, xp, health, healthy, inventory, experience, levelEvents)
		return live, healthy, inventory, experience
	}
	clockMatch := func() bool {
		return len(clocks) == 1 && clocks[0].age == age && len(clocks[0].rows) == 2 &&
			slices.Contains(clocks[0].rows, worldClockRowBB{id: 0, total: age, rate: 1}) &&
			slices.Contains(clocks[0].rows, worldClockRowBB{id: 1, total: age, rate: 1})
	}
	live, healthy, inventory, experience := readReturn("credits")
	wantPose := endCreditsPose{pos: [3]float64{-4.5, -48, -7.5}, yaw: effective.yaw, pitch: effective.pitch}
	t.Run("first-credits", func(t *testing.T) {
		if arrival.dim != effective.dimension || arrival.dimType != 0 || arrival.mode != server.GameModeAdventure || !arrival.flat || arrival.deathLoc || arrival.cooldown != 0 || arrival.dataKept != 1 {
			t.Errorf("return Respawn = %+v, want Overworld Adventure, no death location or cooldown and data-kept mask 1", arrival)
		}
		if pose != wantPose || !live {
			t.Errorf("return pose %+v, live=%t, want %+v and post-load receipt", pose, live, wantPose)
		}
		wantOrder := []string{"Abilities", "Respawn", "Sync Position", "Default Spawn", "Difficulty", "Experience", "Initialize Border", "Update Time", "Default Spawn", "Game Event 13=0", "Ticking State", "Ticking Step"}
		if !slices.Equal(order, wantOrder) || !slices.Equal(presented, []savedWorldSpawn{effective, effective}) || !clockMatch() {
			t.Errorf("return synchronization order=%v, Default Spawn records=%+v, clocks=%+v, want %v, two effective records and both clocks at age %d", order, presented, clocks, wantOrder, age)
		}
		if !healthy || !inventory || !experience || !slices.Equal(health, []endReturnHealth{damageHealth}) ||
			!slices.Equal(xp, []deathXPSync{initialXP, initialXP}) || !slices.Equal(stateOrder, []string{"Set Experience", "Set Health", "Set Experience"}) {
			t.Errorf("credits state: health retained=%t inventory retained=%t experience retained=%t, health=%+v XP=%+v order=%v", healthy, inventory, experience, health, xp, stateOrder)
		}
	})

	// Re-enter the End and walk into the same exit. The client sends no
	// Client Command here, so any Respawn receipt is the portal path itself.
	t.Run("repeat-portal", func(t *testing.T) {
		stage(false)
		predicate("if data entity @s {seenCredits:1b}", "end-repeat-seen-credits")
		repeat = true
		order, presented, clocks, xp, health, stateOrder, levelEvents = nil, nil, nil, nil, nil, nil, nil
		arrival, pose, seenPose = respawnFields{}, endCreditsPose{}, false
		if err := client.Move(100.5, 100, 0.5, 25, -15, true); err != nil {
			t.Fatal(err)
		}
		live, healthy, inventory, experience := readReturn("repeat")
		if arrival.dim != effective.dimension || arrival.dimType != 0 || arrival.mode != server.GameModeAdventure || !arrival.flat || arrival.deathLoc || arrival.cooldown != 10 || arrival.dataKept != 3 {
			t.Errorf("repeat exit Respawn = %+v, want Overworld Adventure, no death location, cooldown 10 and data-kept mask 3", arrival)
		}
		if !live || !healthy || !inventory || !experience || pose != wantPose || !slices.Equal(health, []endReturnHealth{damageHealth}) ||
			!slices.Equal(xp, []deathXPSync{initialXP}) || !slices.Equal(stateOrder, []string{"Set Health", "Set Experience"}) {
			t.Errorf("repeat exit pose=%+v position=%t health retained=%t inventory retained=%t experience retained=%t, health=%+v XP=%+v order=%v", pose, live, healthy, inventory, experience, health, xp, stateOrder)
		}
		wantOrder := []string{"Respawn", "Difficulty", "Sync Position", "Abilities", "Initialize Border", "Update Time", "Default Spawn", "Game Event 13=0", "Ticking State", "Ticking Step"}
		if !slices.Equal(order, wantOrder) || !slices.Equal(presented, []savedWorldSpawn{effective}) || !clockMatch() {
			t.Errorf("repeat exit synchronization order=%v, Default Spawn records=%+v, clocks=%+v, want %v, one effective record and both clocks at age %d", order, presented, clocks, wantOrder, age)
		}
		command("save-all flush", "commands.save.success")
		checkSavedWorldSpawn(t, worldDir, raw)
	})
}

type endReturnHealth struct {
	health, saturation float32
	food               int32
}

func decodeEndReturnHealth(t *testing.T, p conformance.Packet) endReturnHealth {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	health, healthErr := r.Float()
	food, foodErr := r.VarInt()
	saturation, saturationErr := r.Float()
	if healthErr != nil || foodErr != nil || saturationErr != nil || r.Remaining() != 0 {
		t.Fatalf("malformed Set Health %x", p.Data)
	}
	return endReturnHealth{health: health, food: food, saturation: saturation}
}

type endCreditsPose struct {
	pos, velocity [3]float64
	yaw, pitch    float32
	flags         int32
}

func decodeEndCreditsPose(t *testing.T, body []byte) endCreditsPose {
	t.Helper()
	r := protocol.NewPacketReader(body)
	if _, err := r.VarInt(); err != nil {
		t.Fatal(err)
	}
	var out endCreditsPose
	for _, vec := range []*[3]float64{&out.pos, &out.velocity} {
		for i := range vec {
			var err error
			if vec[i], err = r.Double(); err != nil {
				t.Fatal(err)
			}
		}
	}
	yaw, yawErr := r.Float()
	pitch, pitchErr := r.Float()
	flags, flagsErr := r.Int()
	if yawErr != nil || pitchErr != nil || flagsErr != nil || r.Remaining() != 0 {
		t.Fatalf("malformed Sync Position %x", body)
	}
	out.yaw, out.pitch, out.flags = yaw, pitch, flags
	return out
}
