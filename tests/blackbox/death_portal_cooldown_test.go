//go:build blackbox

package blackbox

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCrossDimensionDeathPortalCooldownParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{
		"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
	}
	ops := map[string]string{"ops.json": opsJSONFor(coldPortalPlayer)}
	source, initial := seedColdPortalWorld(t, ctx, jar, props, ops)

	t.Run("vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		world := filepath.Join(dir, "world")
		copyColdPortalWorld(t, source, world)
		addr, stop := startVanillaInDir(t, jar, port, props, ops, dir)
		defer stop()
		checkCrossDimensionDeathPortalCooldown(t, checkColdPortalJoin(t, ctx, addr, initial, coldPortalSeed), world)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		world := filepath.Join(t.TempDir(), "world")
		copyColdPortalWorld(t, source, world)
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.WorldDir = world
			s.GameMode = server.GameModeAdventure
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.GenerateStructures = false
		})
		checkCrossDimensionDeathPortalCooldown(t, checkColdPortalJoin(t, ctx, addr, initial, coldPortalSeed), world)
	})
}

func checkCrossDimensionDeathPortalCooldown(t *testing.T, driver *movingBorderDriver, worldDir string) {
	t.Helper()
	actor := driver.client
	age := driver.age()
	spawn := savedWorldSpawn{dimension: "minecraft:the_nether", pos: [3]int32{12, 203, -9}, yaw: -137.5, pitch: 23.25}
	movingBorderReply(t, driver.command("execute in minecraft:the_nether run forceload add 12 -9"), "commands.forceload.added.single")
	movingBorderReply(t, driver.command("execute in minecraft:the_nether run setblock 12 200 -9 minecraft:stone"), "commands.setblock.success")
	movingBorderReply(t, driver.command(spawn.command()), "commands.setworldspawn.success")
	requireAnchorHandoffState(driver, "death-cooldown-ready", "in minecraft:the_nether if block 12 200 -9 minecraft:stone if block 12 201 -9 minecraft:air")
	before := getColdPortalCooldown(t, driver)
	if before <= 0 {
		t.Fatalf("death source cooldown = %d, want positive", before)
	}
	t.Logf("source cooldown before kill = %d", before)
	requireAnchorHandoffState(driver, "death-cooldown-source-dimension", "if dimension minecraft:overworld")
	requireAnchorHandoffState(driver, "death-cooldown-source-pose", "if entity @s[x=0.5,y=-60,z=0.5,distance=..0.01] unless data entity @s {PortalCooldown:0}")
	if err := actor.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	death := mixedWait(t, actor, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
	eid, err := protocol.NewPacketReader(death.Data).VarInt()
	if err != nil || eid != actor.EntityID {
		t.Fatalf("Combat Death entity %d, error %v, want %d", eid, err, actor.EntityID)
	}
	t.Logf("guarded death in the Overworld at positive cooldown, live pre-death sample %d, entity %d", before, eid)
	mixedSend(t, actor, server.IDPlayClientStatusSB, []byte{0})
	respawn := mixedWait(t, actor, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	info := decodeRespawnBlackbox(t, "death cooldown", respawn.Data)
	t.Logf("death Respawn %+v raw=%x", info, respawn.Data)
	if info.dimType != 3 || info.dim != spawn.dimension || info.mode != server.GameModeAdventure || !info.flat || !info.deathLoc || info.dataKept != 0 || info.cooldown != 0 {
		t.Errorf("death Respawn %+v, want Nether Adventure, death location, zero cooldown and keep mask", info)
	}
	deadAt := [3]int32{0, -60, 0}
	checkLastDeathLocation(t, respawn, &deadAt)
	position := mixedWait(t, actor, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
	wantPos := [3]float64{12.5, 201, -8.5}
	checkAnchorSync(t, "death admission", position.Data, wantPos, spawn.yaw, spawn.pitch)
	arrival := endCooldownArrival{pose: decodeEndCreditsPose(t, position.Data)}
	arrival.awaitTerrain(t, driver.ctx, actor, "death admission")
	waitEffectiveSpawnFrames(t, driver, "after death admission")
	requireAnchorHandoffState(driver, "death-cooldown-admitted", `if dimension minecraft:the_nether if entity @s[x=12.5,y=201,z=-8.5,distance=..0.01] if data entity @s {Health:20f}`)
	driver.expectAge(age)
	live := getColdPortalCooldown(t, driver)
	if live != 0 {
		t.Errorf("admitted death body live cooldown = %d, want zero", live)
	}
	movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
	saved := readPlayerSaveNBT(t, worldDir, coldPortalPlayer)
	pos, _ := saved["Pos"].(nbt.List)
	t.Logf("after death admission live cooldown=%d, saved cooldown %T(%v), dimension=%v, pose=%#v", live, saved["PortalCooldown"], saved["PortalCooldown"], saved["Dimension"], pos)
	if saved["PortalCooldown"] != int32(0) || saved["Dimension"] != spawn.dimension || pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{wantPos[0], wantPos[1], wantPos[2]}) {
		t.Errorf("death save cooldown=%T(%v), dimension=%v, pose=%#v, want integer zero at Nether arrival", saved["PortalCooldown"], saved["PortalCooldown"], saved["Dimension"], pos)
	}
}
