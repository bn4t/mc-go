//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const endEntryActor, endEntryObserver = "EndCoolDriver", "EndCoolWatch"

func TestPhysicalEndEntryCooldownParity(t *testing.T) {
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		addr, stop := startVanillaInDir(t, jar, port, map[string]string{
			"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
		}, map[string]string{"ops.json": opsJSONFor(endEntryActor, endEntryObserver)}, dir)
		defer stop()
		checkPhysicalEndEntryCooldown(t, addr, filepath.Join(dir, "world"))
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		worldDir := t.TempDir()
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.WorldDir = worldDir
			s.GameMode = server.GameModeAdventure
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.GenerateStructures = false
		})
		checkPhysicalEndEntryCooldown(t, addr, worldDir)
	})
}

func checkPhysicalEndEntryCooldown(t *testing.T, addr, worldDir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	actor := compactSaveOpen(t, ctx, addr, 776, endEntryActor)
	driver := movingBorderDriver{t: t, ctx: ctx, client: actor}
	movingBorderReply(t, driver.command("tick freeze"), "commands.tick.status.frozen")
	age := driver.age()
	movingBorderReply(t, driver.command("gamerule minecraft:spawn_mobs false"), "commands.gamerule.set")

	// Keep the destination column resident before the timed player field starts.
	observer := compactSaveOpen(t, ctx, addr, 776, endEntryObserver)
	witness := movingBorderDriver{t: t, ctx: ctx, client: observer}
	if err := observer.Command("execute in minecraft:the_end run tp @s 107.5 49 0.5 0 0"); err != nil {
		t.Fatal(err)
	}
	transfer := mixedWait(t, observer, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	if got := decodeRespawnBlackbox(t, "warm observer", transfer.Data); got.dim != "minecraft:the_end" || got.cooldown != 0 {
		t.Fatalf("observer command transfer = %+v", got)
	}
	mixedWait(t, observer, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
	loadEndEntryColumn(t, observer)
	movingBorderReply(t, witness.command("fill 104 48 0 107 48 0 minecraft:stone"), "commands.fill.success")
	witness.command("fill 104 49 0 107 51 0 minecraft:air")
	observerPos := [3]float64{107.5, 49, .5}
	if err := observer.Command("tp @s 107.5 49 0.5 0 0"); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "supported observer", waitFractionalPlayerPosition(t, observer, observerPos).Data, observerPos, 0, 0)
	requireAnchorHandoffState(&witness, "end-entry-resident", "if dimension minecraft:the_end if entity @s[x=107.5,y=49,z=0.5,distance=..0.01] if block ~ ~-1 ~ minecraft:stone if block ~ ~ ~ minecraft:air")

	stage := [3]float64{1.5, -60, .5}
	if err := actor.Command("tp @s 1.5 -60 0.5 25 -15"); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "portal staging", waitFractionalPlayerPosition(t, actor, stage).Data, stage, 25, -15)
	movingBorderReply(t, driver.command("setblock 0 -60 0 minecraft:end_portal"), "commands.setblock.success")
	requireAnchorHandoffState(&driver, "end-entry-stage", "if dimension minecraft:overworld if entity @s[x=1.5,y=-60,z=0.5,distance=..0.01] if data entity @s {PortalCooldown:0} if block 0 -60 0 minecraft:end_portal")
	if err := actor.Move(.5, -60, .5, 25, -15, true); err != nil {
		t.Fatal(err)
	}
	mixedSend(t, actor, server.IDPlayClientTickEndSB, nil)
	respawn := mixedWait(t, actor, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	info := decodeRespawnBlackbox(t, "physical End entry", respawn.Data)
	position := mixedWait(t, actor, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
	pose := decodeEndCreditsPose(t, position.Data)
	wantPose := endCreditsPose{pos: [3]float64{100.5, 49, .5}, yaw: 90, flags: 496}
	t.Logf("physical End entry Respawn=%+v (%x), Sync Position=%+v", info, respawn.Data, pose)
	if info.dimType != 2 || info.dim != "minecraft:the_end" || info.cooldown != 10 || info.dataKept != 3 ||
		info.mode != server.GameModeAdventure || !info.flat || info.deathLoc || pose != wantPose {
		t.Errorf("unexpected physical End entry Respawn or Sync Position")
	}

	// Read live and flushed values at the observed air landing. Issue both
	// commands before draining destination terrain or sending Player Loaded.
	if err := observer.Command("data get entity " + endEntryActor + " PortalCooldown"); err != nil {
		t.Fatal(err)
	}
	if err := observer.Command("execute as " + endEntryActor + " at @s if dimension minecraft:the_end if entity @s[x=100.5,y=49,z=0.5,distance=..0.01] if block ~ ~ ~ minecraft:air run save-all flush"); err != nil {
		t.Fatal(err)
	}
	var live int64
	var liveReceipt, saveReceipt bool
	fenceCtx, release := context.WithTimeout(ctx, 15*time.Second)
	defer release()
	if err := compactSaveFence(fenceCtx, observer, "end-entry-snapshot", func(packet conformance.Packet) {
		if packet.ID != server.IDPlaySystemChatCB {
			return
		}
		key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
		if !ok {
			return
		}
		switch key {
		case "commands.save.success":
			saveReceipt = true
		case "commands.data.entity.query":
			if len(args) != 2 {
				return
			}
			var err error
			live, err = strconv.ParseInt(playerRotationTextBB(args[1]), 10, 32)
			if err != nil {
				t.Fatalf("expected a live integer cooldown, got %#v", args[1])
			}
			liveReceipt = true
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !saveReceipt {
		t.Fatalf("no completed flush at the air landing, live cooldown=%d receipt=%t", live, liveReceipt)
	}
	saved := readPlayerSaveNBT(t, worldDir, endEntryActor)
	cooldown, typed := saved["PortalCooldown"].(int32)
	persisted, _ := saved["Pos"].(nbt.List)
	t.Logf("air landing live PortalCooldown=%d receipt=%t, saved PortalCooldown=%T(%v), Dimension=%v Pos=%#v", live, liveReceipt, saved["PortalCooldown"], saved["PortalCooldown"], saved["Dimension"], persisted)
	if !liveReceipt || live <= 0 || !typed || cooldown <= 0 || saved["Dimension"] != "minecraft:the_end" ||
		persisted.Elem != nbt.TagDouble || !slices.Equal(persisted.Items, []any{100.5, float64(49), .5}) {
		t.Error("expected positive live and saved cooldown at the same air landing")
	}
	loadEndEntryColumn(t, actor)
	driver.expectAge(age)
}

func loadEndEntryColumn(t *testing.T, c *conformance.PlayClient) {
	t.Helper()
	var center bool
	mixedWait(t, c, func(p conformance.Packet) bool {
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
	})
	mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
}
