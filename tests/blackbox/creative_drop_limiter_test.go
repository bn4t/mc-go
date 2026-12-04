//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const (
	creativeBudgetFrames       = "DropBudgetFrames"
	creativeBudgetCapacity     = 74
	creativeBudgetRefillFrames = 20
)

func TestCreativeMenuDropRateParity(t *testing.T) {
	const actorName, peerName = "DropBudgetActor", "DropBudgetPeer"
	targets := requireBlackboxFiles(t,
		map[string]string{
			"gamemode": "creative", "view-distance": "2", "simulation-distance": "2",
			"spawn-monsters": "false", "spawn-animals": "false",
		},
		map[string]string{"ops.json": opsJSONFor(actorName, peerName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeCreative
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(actorName, 4)
			s.SetOpLevel(peerName, 4)
		})
	defer targets.cleanup()
	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			checkCreativeMenuDropRate(t, endpoint.addr, actorName, peerName)
		})
	}
}

func checkCreativeMenuDropRate(t *testing.T, addr, actorName, peerName string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	actor := compactSaveOpen(t, ctx, addr, 776, actorName)
	peer := compactSaveOpen(t, ctx, addr, 776, peerName)
	d := movingBorderDriver{t: t, ctx: ctx, client: actor}
	p := movingBorderDriver{t: t, ctx: ctx, client: peer}
	movingBorderReply(t, d.command("fill 3 161 5 13 161 13 minecraft:dirt"), "commands.fill.success")
	actorPos, peerPos := [3]float64{6.5, 162, 10.5}, [3]float64{10.5, 162, 10.5}
	placeNoteUsePlayer(t, ctx, actor, actorPos)
	placeNoteUsePlayer(t, ctx, peer, peerPos)
	noteUseCondition(t, &d, "if entity @s[gamemode=creative] unless entity @e[type=minecraft:item,x=8.5,y=163,z=10.5,distance=..5]")
	noteUseCondition(t, &p, "if entity @s[gamemode=creative]")
	movingBorderReply(t, d.command("scoreboard objectives add "+creativeBudgetFrames+" minecraft.custom:minecraft.play_time"),
		"commands.scoreboard.objectives.add.success")
	movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+creativeBudgetFrames), "commands.scoreboard.objectives.display.set")
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	frozenAge := d.age()

	setRate := func(rate int) {
		movingBorderReply(t, d.command(fmt.Sprintf("tick rate %d", rate)), "commands.tick.rate.success")
	}
	peerTag := queryCakeParityTag(t, ctx, peer, 7900, peer.EntityID)
	peerUUID, ok := peerTag["UUID"].([]int32)
	if !ok || len(peerUUID) != 4 {
		t.Fatalf("missing peer player UUID: %#v", peerTag["UUID"])
	}

	// Prove the exact negative-slot ingress on the independent peer first.
	// Its item leaves the main actor's drop budget untouched.
	peerWire, actorWire := newAllayPickupWire(t), newAllayPickupWire(t)
	sendCreativeBudgetStack(t, peer, -1, "emerald", 3)
	sendCreativeBudgetStatistics(t, peer)
	peerStats := readCreativeBudgetStatistics(t, ctx, peer, peerWire, creativeBudgetStats{})
	if peerStats.drops != 1 || peerStats.items != 3 {
		t.Fatalf("single positive ingress ffff039f070000: peer stats=%+v queued item spawns=%+v", peerStats, peerWire.spawns)
	}
	requireCreativeBudgetSpawns(t, ctx, peer, actor, peerWire, actorWire, 1, "positive-ingress")
	spawn := peerWire.spawns[0]
	if math.Abs(spawn.position[0]-peerPos[0]) >= 1 {
		t.Fatalf("single item did not start near its peer source: %+v", spawn)
	}
	typed := queryAllayPickupEntity(t, ctx, peer, spawn.id, spawn.uuid, 7901, peerWire.observe)
	if !heldNoteHeadStackIs(allayPickupGroundStack(typed), "minecraft:emerald", 3) {
		t.Fatalf("peer dropped wrong item: %#v", typed)
	}
	thrower, ok := typed["Thrower"].([]int32)
	if !ok || !slices.Equal(thrower, peerUUID) || typed["Owner"] != nil {
		t.Fatalf("peer item Thrower=%#v Owner=%#v, want peer UUID %v and unrestricted pickup",
			typed["Thrower"], typed["Owner"], peerUUID)
	}
	delay, ok := typed["PickupDelay"].(int16)
	if !ok || delay <= 0 || delay == 32767 {
		t.Fatalf("peer item PickupDelay=%#v, want finite positive TAG_Short", typed["PickupDelay"])
	}
	d.expectAge(frozenAge)
	t.Logf("peer UUID=%v item UUID=%v Thrower=%v pickup delay=%d", peerUUID, spawn.uuid, thrower, delay)

	setRate(1)
	waitCreativeBudgetFrame(t, ctx, actor, 1)
	owner, watcher := newAllayPickupWire(t), newAllayPickupWire(t)
	initial := measureCreativeBudgetBurst(t, ctx, actor, owner, creativeBudgetStats{}, 96, 4)
	admitted := initial.major.drops
	if initial.before.drops != 0 || initial.before.items != 0 ||
		admitted != creativeBudgetCapacity || initial.major.items != 3*creativeBudgetCapacity || initial.extra != initial.major {
		t.Fatalf("same-frame initial burst=%+v, want %d drops followed by four rejections", initial, creativeBudgetCapacity)
	}
	requireCreativeBudgetSpawns(t, ctx, actor, peer, owner, watcher, int(admitted), "initial")
	noteUseCondition(t, &d, "if items entity @s hotbar.2 minecraft:gold_ingot[count=2]")

	// The displayed objective began during setup, after the persistent
	// native statistics clock. Use a local baseline for its elapsed count.
	rechargeStart := readEndReturnInteger(t, &d, "scoreboard players get @s "+creativeBudgetFrames, "commands.scoreboard.players.get.success")
	setRate(20)
	waitCreativeBudgetFrame(t, ctx, actor, rechargeStart+64)
	setRate(1)
	waitCreativeBudgetFrame(t, ctx, actor, rechargeStart+64)
	owner, watcher = newAllayPickupWire(t), newAllayPickupWire(t)
	const recoveryAttempts = 16
	recovery := measureCreativeBudgetBurst(t, ctx, actor, owner, initial.extra, recoveryAttempts, 0)
	refill, frames := recovery.major.drops-initial.extra.drops, recovery.before.frame-initial.extra.frame
	if frames < 64 {
		t.Fatalf("recovery crossed only %d admitted frames: initial=%+v recovery=%+v", frames, initial, recovery)
	}
	// One admitted frame makes room for the first item at the limit.
	// Each further block of 20 frames makes room for another item.
	expected := min(recoveryAttempts, creativeBudgetCapacity, 1+(frames-1)/creativeBudgetRefillFrames)
	if recovery.before.drops != initial.extra.drops || recovery.before.items != initial.extra.items ||
		refill != expected || recovery.major.items-recovery.before.items != 3*expected || recovery.extra != recovery.major {
		t.Fatalf("recovery admitted %d, want %d after %d player frames: initial=%+v recovery=%+v",
			refill, expected, frames, initial, recovery)
	}
	requireCreativeBudgetSpawns(t, ctx, actor, peer, owner, watcher, int(expected), "recovery")
	d.expectAge(frozenAge)
	t.Logf("frozen game time=%d initial=%+v recovery=%+v re-admitted=%d after %d player frames", frozenAge, initial, recovery, refill, frames)
}

type creativeBudgetStats struct {
	frame, drops, items int32
}

type creativeBudgetBurst struct {
	before, major, extra creativeBudgetStats
}

// Statistics and Creative slot packets share the native PacketProcessor.
// Command replies can run from a different queue before earlier Play packets.
func measureCreativeBudgetBurst(t *testing.T, ctx context.Context, actor *conformance.PlayClient, wire *allayPickupWire, prior creativeBudgetStats, major, extra int) creativeBudgetBurst {
	t.Helper()
	sendCreativeBudgetStatistics(t, actor)
	for range major {
		sendCreativeBudgetStack(t, actor, -1, "emerald", 3)
	}
	sendCreativeBudgetStatistics(t, actor)
	for range extra {
		sendCreativeBudgetStack(t, actor, -1, "emerald", 3)
	}
	if extra > 0 {
		// A normal addressed write must still work while the drop path is saturated.
		sendCreativeBudgetStack(t, actor, 38, "gold_ingot", 2)
	}
	sendCreativeBudgetStatistics(t, actor)

	before := readCreativeBudgetStatistics(t, ctx, actor, wire, prior)
	afterMajor := readCreativeBudgetStatistics(t, ctx, actor, wire, before)
	afterExtra := readCreativeBudgetStatistics(t, ctx, actor, wire, afterMajor)
	if before.frame <= 0 || before.frame != afterMajor.frame || before.frame != afterExtra.frame {
		t.Fatalf("uncontrolled batch player frames: before=%+v major=%+v extra=%+v", before, afterMajor, afterExtra)
	}
	return creativeBudgetBurst{before: before, major: afterMajor, extra: afterExtra}
}

func sendCreativeBudgetStatistics(t *testing.T, c *conformance.PlayClient) {
	t.Helper()
	if err := c.SendPacket(server.IDPlayClientStatusSB, []byte{1}); err != nil {
		t.Fatal(err)
	}
}

func readCreativeBudgetStatistics(t *testing.T, ctx context.Context, c *conformance.PlayClient, wire *allayPickupWire, stats creativeBudgetStats) creativeBudgetStats {
	t.Helper()
	p := waitNoteUsePacket(t, ctx, c, "ordered Award Stats receipt", func(p conformance.Packet) bool {
		wire.observe(p)
		return p.ID == server.LatestVersion().IDs.PlayAwardStats
	})
	r := protocol.NewPacketReader(p.Data)
	rows, err := r.VarInt()
	if err != nil || rows < 0 || int(rows) > r.Remaining()/3 {
		t.Fatalf("malformed Award Stats row count %d: %v (%x)", rows, err, p.Data)
	}
	for range rows {
		category, a := r.VarInt()
		id, b := r.VarInt()
		value, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			t.Fatalf("malformed Award Stats row: %v %v %v (%x)", a, b, c, p.Data)
		}
		switch {
		case category == 8 && id == server.CustomStatIDs["play_time"]:
			stats.frame = value
		case category == 8 && id == server.CustomStatIDs["drop"]:
			stats.drops = value
		case category == 5 && id == world.ItemIDs["emerald"]:
			stats.items = value
		}
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing Award Stats bytes %x", p.Data)
	}
	return stats
}

func waitCreativeBudgetFrame(t *testing.T, ctx context.Context, c *conformance.PlayClient, minFrame int32) {
	t.Helper()
	waitNoteUsePacket(t, ctx, c, fmt.Sprintf("admitted %s frame >= %d", c.Username(), minFrame), func(p conformance.Packet) bool {
		if p.ID != server.IDPlayUpdateScore {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		holder, a := r.String()
		objective, b := r.String()
		frame, cErr := r.VarInt()
		if a != nil || b != nil || cErr != nil {
			t.Fatalf("malformed frame scoreboard packet %x", p.Data)
		}
		return holder == c.Username() && objective == creativeBudgetFrames && frame >= minFrame
	})
}

func sendCreativeBudgetStack(t *testing.T, c *conformance.PlayClient, slot int16, name string, count int32) {
	t.Helper()
	id, ok := world.ItemIDs[name]
	if !ok {
		t.Fatalf("unknown canonical item %s", name)
	}
	var b protocol.Buffer
	b.Short(slot)
	b.VarInt(count)
	b.VarInt(id)
	b.VarInt(0)
	b.VarInt(0)
	if err := c.SendPacket(server.IDPlayCreativeSlotSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func requireCreativeBudgetSpawns(t *testing.T, ctx context.Context, actor, peer *conformance.PlayClient, owner, watcher *allayPickupWire, want int, phase string) {
	t.Helper()
	for _, receiver := range []struct {
		client *conformance.PlayClient
		wire   *allayPickupWire
	}{
		{actor, owner},
		{peer, watcher},
	} {
		if len(receiver.wire.spawns) < want {
			waitNoteUsePacket(t, ctx, receiver.client, phase+" item spawns", func(p conformance.Packet) bool {
				receiver.wire.observe(p)
				return len(receiver.wire.spawns) >= want
			})
		}
		noteUseFence(t, ctx, receiver.client, "creative-budget-spawns-"+phase, receiver.wire.observe)
		if got := len(receiver.wire.spawns); got != want {
			t.Fatalf("%s %s received %d item spawns, want %d", phase, receiver.client.Username(), got, want)
		}
	}
	matched := make(map[int32]allayPickupItemSpawn, want)
	for _, spawn := range owner.spawns {
		if _, exists := matched[spawn.id]; exists {
			t.Fatalf("duplicate %s owner item %+v", phase, spawn)
		}
		matched[spawn.id] = spawn
	}
	for _, spawn := range watcher.spawns {
		if got, ok := matched[spawn.id]; !ok || got != spawn {
			t.Fatalf("%s watcher item %+v has no identical owner receipt", phase, spawn)
		}
		delete(matched, spawn.id)
	}
}
