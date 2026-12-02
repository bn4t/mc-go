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

const endCooldownActor, endCooldownObserver = "EndCoolDriver", "EndCoolWatch"

func TestCrossDimensionEndPortalCooldownParity(t *testing.T) {
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		addr, stop := startVanillaInDir(t, jar, port, map[string]string{
			"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
		}, map[string]string{"ops.json": opsJSONFor(endCooldownActor, endCooldownObserver)}, dir)
		defer stop()
		checkCrossDimensionEndPortalCooldown(t, addr, filepath.Join(dir, "world"))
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
		checkCrossDimensionEndPortalCooldown(t, addr, worldDir)
	})
}

func checkCrossDimensionEndPortalCooldown(t *testing.T, addr, worldDir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, endCooldownActor)
	defer c.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	command := func(cmd, key string) { movingBorderReply(t, d.command(cmd), key) }
	command("tick freeze", "commands.tick.status.frozen")
	age := d.age()
	command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
	command("scoreboard objectives add PendingReturnFrame minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
	const overworld, end = "minecraft:overworld", "minecraft:the_end"
	raw := savedWorldSpawn{dimension: overworld, pos: [3]int32{8, -60, 4}, yaw: -37.5, pitch: 12.25}
	command(raw.command(), "commands.setworldspawn.success")

	spy := compactSaveOpen(t, ctx, addr, 776, endCooldownObserver)
	defer spy.Close()
	w := movingBorderDriver{t: t, ctx: ctx, client: spy}
	if err := spy.Command("execute in minecraft:the_end run tp @s 107.5 49 0.5 0 0"); err != nil {
		t.Fatal(err)
	}
	warm := readEndCooldownArrival(t, spy, "warm End", end)
	warm.awaitTerrain(t, ctx, spy, "warm End")
	movingBorderReply(t, w.command("fill 104 48 0 107 48 0 minecraft:stone"), "commands.fill.success")
	w.command("fill 104 49 0 107 51 0 minecraft:air")
	movingBorderReply(t, w.command("setblock 104 49 0 minecraft:end_portal"), "commands.setblock.success")
	if err := spy.Command("tp @s 107.5 49 0.5 0 0"); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "supported observer", waitFractionalPlayerPosition(t, spy, [3]float64{107.5, 49, 0.5}).Data, [3]float64{107.5, 49, .5}, 0, 0)
	requireAnchorHandoffState(&w, "cross-end-observer-dimension", "if dimension minecraft:the_end")
	requireAnchorHandoffState(&w, "cross-end-observer-portal", "if block 104 49 0 minecraft:end_portal")
	requireAnchorHandoffState(&w, "cross-end-observer-stage", "if block 105 49 0 minecraft:air if block 105 48 0 minecraft:stone")
	requireAnchorHandoffState(&w, "cross-end-observer-holds-column", "if entity @s[x=107.5,y=49,z=0.5,distance=..0.01]")

	overworldPortalReady := false
	stage := func(dim, token string, pos [3]float64, portal string) int32 {
		t.Helper()
		if err := c.Command(fmt.Sprintf("tp @s %g %g %g 25 -15", pos[0], pos[1], pos[2])); err != nil {
			t.Fatal(err)
		}
		position := waitFractionalPlayerPosition(t, c, pos)
		checkAnchorSync(t, token, position.Data, pos, 25, -15)
		teleportID, err := protocol.NewPacketReader(position.Data).VarInt()
		if err != nil {
			t.Fatal(err)
		}
		if dim == overworld && !overworldPortalReady {
			// The fresh actor can spawn in the source block before this move.
			command("setblock 0 -60 0 minecraft:end_portal", "commands.setblock.success")
			overworldPortalReady = true
		}
		requireAnchorHandoffState(&d, token, fmt.Sprintf("if dimension %s if entity @s[x=%g,y=%g,z=%g,distance=..0.01] if data entity @s {PortalCooldown:0} %s", dim, pos[0], pos[1], pos[2], portal))
		return teleportID
	}
	move := func(x, y float64) {
		t.Helper()
		if err := c.Move(x, y, 0.5, 25, -15, true); err != nil {
			t.Fatal(err)
		}
		mixedSend(t, c, server.IDPlayClientTickEndSB, nil)
	}
	waitZero := func(label string) {
		t.Helper()
		token := "cross-end-ready-" + label
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if slices.ContainsFunc(d.command(`execute if block ~ ~ ~ minecraft:air if data entity @s {PortalCooldown:0} run tellraw @s "`+token+`"`), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("no typed zero cooldown while outside a portal after %s", label)
	}
	snapshot := func(phase string, arrival endCooldownArrival, positive bool) {
		t.Helper()
		// The already-loaded observer pipelines its commands. The flush guard
		// binds the saved sample to the actor's position outside a portal.
		if err := spy.Command("data get entity " + endCooldownActor + " PortalCooldown"); err != nil {
			t.Fatal(err)
		}
		pos := arrival.pose.pos
		flush := fmt.Sprintf("execute as %s at @s if dimension %s if entity @s[x=%g,y=%g,z=%g,distance=..0.01] if block ~ ~ ~ minecraft:air run save-all flush",
			endCooldownActor, arrival.info.dim, pos[0], pos[1], pos[2])
		if err := spy.Command(flush); err != nil {
			t.Fatal(err)
		}
		var live, savedReceipt bool
		var cooldown int32
		fenceCtx, release := context.WithTimeout(ctx, 15*time.Second)
		defer release()
		if err := compactSaveFence(fenceCtx, spy, "cross-end-snapshot-"+phase, func(p conformance.Packet) {
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok {
				return
			}
			if key == "commands.save.success" {
				savedReceipt = true
			}
			if key == "commands.data.entity.query" && len(args) == 2 {
				value, err := strconv.ParseInt(playerRotationTextBB(args[1]), 10, 32)
				if err != nil {
					t.Fatalf("%s invalid live cooldown integer component %#v", phase, args[1])
				}
				live, cooldown = true, int32(value)
			}
		}); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s typed Respawn=%+v, Sync Position=%+v, live PortalCooldown=%d receipt=%t, guarded Save All=%t", phase, arrival.info, arrival.pose, cooldown, live, savedReceipt)
		if !live || !savedReceipt || (positive && cooldown <= 0) || (!positive && cooldown != 0) {
			t.Fatalf("%s live cooldown=%d receipt=%t guarded flush=%t, expected positive=%t at air arrival", phase, cooldown, live, savedReceipt, positive)
		}
		saved := readPlayerSaveNBT(t, worldDir, endCooldownActor)
		value, asInt := saved["PortalCooldown"].(int32)
		persisted, _ := saved["Pos"].(nbt.List)
		t.Logf("%s saved Dimension=%v Pos=%#v PortalCooldown=%T(%v)", phase, saved["Dimension"], persisted, saved["PortalCooldown"], saved["PortalCooldown"])
		if !asInt || (positive && value <= 0) || (!positive && value != 0) || saved["Dimension"] != arrival.info.dim ||
			persisted.Elem != nbt.TagDouble || !slices.Equal(persisted.Items, []any{pos[0], pos[1], pos[2]}) {
			t.Errorf("%s persisted sample lost the typed cooldown or landing pose", phase)
		}
		arrival.awaitTerrain(t, ctx, c, phase)
		d.expectAge(age)
	}

	entry := func(phase string) {
		t.Helper()
		stage(overworld, phase+"-staged", [3]float64{1.5, -60, 0.5}, "if block 0 -60 0 minecraft:end_portal")
		move(0.5, -60)
		arrival := readEndCooldownArrival(t, c, phase, end)
		want := endCreditsPose{pos: [3]float64{100.5, 49, 0.5}, yaw: 90, flags: 496}
		checkEndCooldownArrival(t, phase, arrival, 2, 10, 3, want)
		snapshot(phase, arrival, true)
		waitZero(phase)
	}
	stageExit := func(phase string) int32 {
		t.Helper()
		teleportID := stage(end, phase+"-staged", [3]float64{105.5, 49, 0.5}, "if block 104 49 0 minecraft:end_portal")
		move(104.5, 49)
		return teleportID
	}
	entry("physical-entry")
	stageExit("first-credits")
	credits := mixedWait(t, c, func(p conformance.Packet) bool {
		if p.ID == server.IDPlayRespawn {
			t.Fatal("first exit Respawn preceded Win Game")
		}
		return p.ID == server.IDPlayGameEvent && len(p.Data) > 0 && p.Data[0] == 4
	})
	if id, value := readForcedEndGameEvent(t, credits); id != 4 || value != 0 {
		t.Fatalf("Win Game = %d/%g", id, value)
	}
	mixedSend(t, c, server.IDPlayClientStatusSB, []byte{0})
	wantReturn := endCreditsPose{pos: [3]float64{8.5, -60, 4.5}, yaw: raw.yaw, pitch: raw.pitch}
	first := readEndCooldownArrival(t, c, "first-credits", overworld)
	checkEndCooldownArrival(t, "first-credits", first, 0, 0, 1, wantReturn)
	snapshot("first-credits", first, false)
	entry("second-physical-entry")
	requireAnchorHandoffState(&d, "cross-end-credits-seen", `if data entity @s {seenCredits:1b}`)
	staleID := stageExit("repeat-return")
	confirms := countEndReturnConfirms(c)
	repeated := readEndCooldownArrival(t, c, "repeat-return", overworld, func() {
		var confirm protocol.Buffer
		confirm.VarInt(staleID)
		mixedSend(t, c, server.IDPlayTeleportConfirmSB, confirm.Bytes())
		awaitEndReturnCommand(t, c, &w, "end-return-stale-confirm")
		measurePendingEndReturn(t, c, &w, worldDir, confirms+1)
	})
	if got := countEndReturnConfirms(c); got != confirms+2 || repeated.teleportID == staleID {
		t.Fatalf("return sent %d confirmations, latest ID %d, stale ID %d", got-confirms, repeated.teleportID, staleID)
	}
	checkEndCooldownArrival(t, "repeat-return", repeated, 0, 10, 3, wantReturn)
	measureEndReturnResumption(t, c, &w)
	repeated.awaitTerrain(t, ctx, c, "repeat-return")
	d.expectAge(age)
	checkSavedWorldSpawn(t, worldDir, raw)
}

func countEndReturnConfirms(c *conformance.PlayClient) int {
	var count int
	for _, event := range c.Transcript() {
		if event.Direction == "serverbound" && event.PacketID == 0 {
			count++
		}
	}
	return count
}

func readEndReturnInteger(t *testing.T, observer *movingBorderDriver, cmd, key string) int32 {
	t.Helper()
	args := movingBorderReply(t, observer.command(cmd), key)
	if len(args) >= 2 {
		if wrapped, ok := args[1].(map[string]any); ok {
			if value, ok := wrapped[""].(int32); ok {
				return value
			}
		}
		if value, err := strconv.ParseInt(playerRotationTextBB(args[1]), 10, 32); err == nil {
			return int32(value)
		}
	}
	t.Fatalf("%s did not return an integer: %#v", cmd, args)
	return 0
}

func endReturnFrames(t *testing.T, observer *movingBorderDriver, player string) int32 {
	t.Helper()
	return readEndReturnInteger(t, observer, "scoreboard players get "+player+" PendingReturnFrame", "commands.scoreboard.players.get.success")
}

func endReturnCooldown(t *testing.T, observer *movingBorderDriver) int32 {
	t.Helper()
	return readEndReturnInteger(t, observer, "data get entity "+endCooldownActor+" PortalCooldown", "commands.data.entity.query")
}

func awaitEndReturnCommand(t *testing.T, actor *conformance.PlayClient, observer *movingBorderDriver, receipt string) {
	t.Helper()
	// This actor command follows the confirmation on the same connection.
	// The observer receives the reply without draining the actor's terrain.
	if err := actor.Command("tellraw " + endCooldownObserver + " " + strconv.Quote(receipt)); err != nil {
		t.Fatal(err)
	}
	fence, stop := context.WithTimeout(observer.ctx, 15*time.Second)
	defer stop()
	if _, err := observer.client.WaitPacket(fence, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, receipt) }); err != nil {
		t.Fatalf("missing ordered actor confirmation receipt %s: %v", receipt, err)
	}
}

func measureEndReturnResumption(t *testing.T, actor *conformance.PlayClient, observer *movingBorderDriver) {
	t.Helper()
	awaitEndReturnCommand(t, actor, observer, "end-return-latest-confirm")
	start := endReturnFrames(t, observer, endCooldownActor)
	last := start
	deadline := time.Now().Add(15 * time.Second)
	for last <= start+10 {
		if time.Now().After(deadline) {
			t.Fatalf("player frames stalled after confirm at %d from %d", last, start)
		}
		last = endReturnFrames(t, observer, endCooldownActor)
		time.Sleep(10 * time.Millisecond)
	}
	if cooldown := endReturnCooldown(t, observer); cooldown != 0 {
		t.Fatalf("live cooldown after confirm and %d player frames = %d, want zero", last-start, cooldown)
	}
	t.Logf("repeat return after latest confirm: actor frames %d→%d, live cooldown zero before Player Loaded", start, last)
}

func measurePendingEndReturn(t *testing.T, actor *conformance.PlayClient, observer *movingBorderDriver, worldDir string, confirms int) {
	t.Helper()
	const landed = "if dimension minecraft:overworld if entity @s[x=8.5,y=-60,z=4.5,distance=..0.01] if block ~ ~ ~ minecraft:air"
	prompt := func(label string) {
		t.Helper()
		message := "pending-return-" + label
		cmd := "execute as " + endCooldownActor + " at @s " + landed + " run tellraw " + endCooldownObserver + " " + strconv.Quote(message)
		if !slices.ContainsFunc(observer.command(cmd), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, message) }) {
			t.Fatalf("missing %s air landing while confirm was pending", label)
		}
	}
	prompt("initial")
	initialCooldown := endReturnCooldown(t, observer)
	if initialCooldown <= 0 {
		t.Fatalf("expected initial live cooldown while waiting for confirm, got %d", initialCooldown)
	}
	actorStart, observerStart := endReturnFrames(t, observer, endCooldownActor), endReturnFrames(t, observer, endCooldownObserver)
	actorEnd, observerEnd := actorStart, observerStart
	deadline := time.Now().Add(15 * time.Second)
	for actorEnd <= actorStart+10 {
		if time.Now().After(deadline) {
			t.Fatalf("player frames stalled while confirm pending, actor %d to %d, observer %d to %d", actorStart, actorEnd, observerStart, observerEnd)
		}
		actorEnd, observerEnd = endReturnFrames(t, observer, endCooldownActor), endReturnFrames(t, observer, endCooldownObserver)
		time.Sleep(10 * time.Millisecond)
	}
	prompt("held")
	settled := endReturnCooldown(t, observer)
	if got := countEndReturnConfirms(actor); got != confirms {
		t.Fatalf("%d extra confirms while Sync Position was unread", got-confirms)
	}
	movingBorderReply(t, observer.command("execute as "+endCooldownActor+" at @s "+landed+" run save-all flush"), "commands.save.success")
	saved := readPlayerSaveNBT(t, worldDir, endCooldownActor)
	persisted, typed := saved["PortalCooldown"].(int32)
	pos, _ := saved["Pos"].(nbt.List)
	if !typed || saved["Dimension"] != "minecraft:overworld" || pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{8.5, float64(-60), 4.5}) {
		t.Fatalf("invalid pending-save cooldown %T(%v) or pose %#v in %v", saved["PortalCooldown"], saved["PortalCooldown"], pos, saved["Dimension"])
	}
	t.Logf("repeat return before latest confirm: actor frames %d→%d, observer frames %d→%d, live cooldown %d→%d, saved TagInt %d, only stale confirmation sent", actorStart, actorEnd, observerStart, observerEnd, initialCooldown, settled, persisted)
	if settled <= 0 || persisted <= 0 {
		t.Error("repeat return lost positive cooldown before teleport confirmation")
	}
}

type endCooldownArrival struct {
	info       respawnFields
	pose       endCreditsPose
	teleportID int32
}

func readEndCooldownArrival(t *testing.T, c *conformance.PlayClient, label, dimension string, beforeSync ...func()) endCooldownArrival {
	t.Helper()
	respawn := mixedWait(t, c, func(p conformance.Packet) bool {
		if p.ID == server.IDPlayGameEvent && len(p.Data) != 0 && p.Data[0] == 4 {
			t.Fatalf("%s unexpectedly emitted Win Game", label)
		}
		return p.ID == server.IDPlayRespawn
	})
	info := decodeRespawnBlackbox(t, label, respawn.Data)
	if info.dim != dimension || info.mode != server.GameModeAdventure {
		t.Fatalf("%s Respawn = %+v, want Adventure in %s", label, info, dimension)
	}
	t.Logf("%s Respawn raw=%x", label, respawn.Data)
	for _, run := range beforeSync {
		run()
	}
	position := mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
	id, err := protocol.NewPacketReader(position.Data).VarInt()
	if err != nil {
		t.Fatal(err)
	}
	return endCooldownArrival{info: info, pose: decodeEndCreditsPose(t, position.Data), teleportID: id}
}

func checkEndCooldownArrival(t *testing.T, phase string, arrival endCooldownArrival, dimensionType, cooldown int32, dataKept byte, pose endCreditsPose) {
	t.Helper()
	i := arrival.info
	if i.dimType != dimensionType || i.cooldown != cooldown || i.dataKept != dataKept || !i.flat || i.deathLoc || arrival.pose != pose {
		t.Errorf("%s unexpected Respawn %+v or Sync Position %+v, want type %d, cooldown %d, keep %d and pose %+v", phase, i, arrival.pose, dimensionType, cooldown, dataKept, pose)
	}
}

func (a endCooldownArrival) awaitTerrain(t *testing.T, ctx context.Context, c *conformance.PlayClient, phase string) {
	t.Helper()
	position := a.pose.pos
	x, z := int32(position[0])>>4, int32(position[2])>>4
	var seen bool
	readyCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if _, err := c.WaitPacket(readyCtx, func(p conformance.Packet) bool {
		switch p.ID {
		case server.IDPlayChunkData:
			r := protocol.NewPacketReader(p.Data)
			gotX, xErr := r.Int()
			gotZ, zErr := r.Int()
			seen = seen || (xErr == nil && zErr == nil && gotX == x && gotZ == z)
		case server.IDPlayChunkBatchDone:
			return seen
		}
		return false
	}); err != nil {
		t.Fatalf("%s destination column and batch: %v", phase, err)
	}
	mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
}
