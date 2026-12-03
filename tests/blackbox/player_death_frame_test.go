//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const deathFrameVictim, deathFrameObserver = "FrameVictim", "FrameWitness"

type deathFrameSample struct {
	age, health, victim, observer, world, deaths int32
	observerAge, observerHealth                  int32
}

// TestPlayerDeathTimeFrameParity samples the early death clock alongside the
// dead and living players' Play Time in frozen and running worlds.
func TestPlayerDeathTimeFrameParity(t *testing.T) {
	runPlayerDeathFrames(t, 0)
}

// TestPlayerDeathTimeTrackingParity checks the death animation's terminal
// event and both tracking removals on the same admitted player frame.
func TestPlayerDeathTimeTrackingParity(t *testing.T) {
	runPlayerDeathFrames(t, 32)
}

// TestEarlyPlayerRespawnTrackingParity checks both tracking streams when
// the respawn request replaces a body before its death animation ends.
func TestEarlyPlayerRespawnTrackingParity(t *testing.T) {
	runPlayerDeathFrames(t, 4)
}

func runPlayerDeathFrames(t *testing.T, respawnAge int32) {
	t.Helper()
	tracking := respawnAge > 0
	goWorld := t.TempDir()
	files := map[string]string{"ops.json": opsJSONFor(deathFrameVictim, deathFrameObserver)}
	commands := []string{
		"scoreboard players set DeathTime DeathFrame -40000",
		"execute if data entity @s DeathTime store result score DeathTime DeathFrame run data get entity @s DeathTime",
		"scoreboard players set Health DeathFrame -1",
		"execute if data entity @s Health store result score Health DeathFrame run data get entity @s Health 1000",
		"scoreboard players set Victim DeathFrame -1",
		"scoreboard players operation Victim DeathFrame = @s " + effectiveSpawnFrameObjective,
		"scoreboard players set Observer DeathFrame -1",
		"scoreboard players operation Observer DeathFrame = " + deathFrameObserver + " " + effectiveSpawnFrameObjective,
		"execute store result score World DeathFrame run time query gametime",
		"scoreboard players set Deaths DeathFrame 0",
		"execute if score @s DeathCalls matches 0.. run scoreboard players operation Deaths DeathFrame = @s DeathCalls",
		"scoreboard players set ObserverAge DeathFrame -40000",
		"execute if data entity " + deathFrameObserver + " DeathTime store result score ObserverAge DeathFrame run data get entity " + deathFrameObserver + " DeathTime",
		"scoreboard players set ObserverHealth DeathFrame -1",
		"execute if data entity " + deathFrameObserver + " Health store result score ObserverHealth DeathFrame run data get entity " + deathFrameObserver + " Health 1000",
		"tellraw @s \"death-frame-atomic\"",
	}
	if tracking {
		commands = append(commands, "tellraw "+deathFrameObserver+" \"death-frame-watcher-atomic\"")
	}
	snapshot := strings.Join(commands, "\n") + "\n"
	for rel, body := range map[string]string{
		"pack.mcmeta": `{"pack":{"description":"atomic death age observations","min_format":107,"max_format":107}}`,
		"data/deathframe/function/snapshot.mcfunction": snapshot,
	} {
		path := filepath.Join("datapacks", "deathframe", rel)
		files[filepath.Join("world", path)] = body
		path = filepath.Join(goWorld, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	targets := requireBlackboxFiles(t, map[string]string{
		"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
	}, files, func(s *server.Server) {
		s.WorldDir = goWorld
		s.GameMode = server.GameModeAdventure
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.GenerateStructures = false
		s.OpsRequired = true
		s.SetOpLevel(deathFrameVictim, 4)
		s.SetOpLevel(deathFrameObserver, 4)
	})
	defer targets.cleanup()
	for _, leg := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(leg.name, func(t *testing.T) { measurePlayerDeathFrames(t, leg.addr, respawnAge) })
	}
}

func measurePlayerDeathFrames(t *testing.T, addr string, respawnAge int32) {
	t.Helper()
	tracking := respawnAge > 0
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	victim := compactSaveOpen(t, ctx, addr, 776, deathFrameVictim)
	defer victim.Close()
	var observer *conformance.PlayClient
	actor := movingBorderDriver{t: t, ctx: ctx, client: victim}
	setup := &actor
	if !tracking {
		observer = compactSaveOpen(t, ctx, addr, 776, deathFrameObserver)
		defer observer.Close()
		setup = &movingBorderDriver{t: t, ctx: ctx, client: observer}
	}
	if !tracking {
		movingBorderReply(t, setup.command("tick freeze"), "commands.tick.status.frozen")
	}
	movingBorderReply(t, setup.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
	movingBorderReply(t, setup.command("gamerule minecraft:immediate_respawn false"), "commands.gamerule.set")
	movingBorderReply(t, setup.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, setup.command("scoreboard objectives add DeathFrame dummy"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, setup.command("scoreboard objectives add DeathCalls deathCount"), "commands.scoreboard.objectives.add.success")
	if !tracking {
		waitEffectiveSpawnFrames(t, setup, "observer admitted under freeze")
	}
	waitEffectiveSpawnFrames(t, &actor, "victim admitted before death")
	if err := victim.Command("tp @s 0.5 -60 0.5 22.5 -11.25"); err != nil {
		t.Fatal(err)
	}
	pos := [3]float64{0.5, -60, 0.5}
	checkAnchorSync(t, "death frame victim pose", waitFractionalPlayerPosition(t, victim, pos).Data, pos, 22.5, -11.25)
	var victimWire, watcherWire deathTrackingTrace
	if tracking {
		// Settle the victim's pose before the witness connects. Capture the
		// pairings from the witness's opening packets or later receipts.
		observer = compactSaveOpen(t, ctx, addr, 776, deathFrameObserver)
		defer observer.Close()
		victimWire = deathTrackingTrace{role: "victim", ids: map[int32]string{victim.EntityID: "victim", observer.EntityID: "watcher"}}
		watcherWire = deathTrackingTrace{role: "watcher", ids: map[int32]string{victim.EntityID: "victim", observer.EntityID: "watcher"}}
		t.Logf("victim entity %d, watcher entity %d", victim.EntityID, observer.EntityID)
		for _, p := range observer.InitialPackets() {
			watcherWire.observe(t, "opening", p)
		}
	}

	var ordinal int
	var previousSample deathFrameSample
	sample := func() deathFrameSample {
		t.Helper()
		var phase string
		if tracking {
			ordinal++
			phase = fmt.Sprintf("sample %d", ordinal)
		}
		if err := victim.Command("function deathframe:snapshot"); err != nil {
			t.Fatal(err)
		}
		fields := [...]string{"DeathTime", "Health", "Victim", "Observer", "World", "Deaths", "ObserverAge", "ObserverHealth"}
		for _, field := range fields {
			if err := victim.Command("scoreboard players get " + field + " DeathFrame"); err != nil {
				t.Fatal(err)
			}
		}
		var values []int32
		var observedPacket bool
		snapshotRan := false
		fence, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := compactSaveFence(fence, victim, "death-frame-sampled", func(p conformance.Packet) {
			if tracking {
				boundary := " before atomic receipt"
				if snapshotRan {
					boundary = " after atomic receipt"
				}
				observedPacket = victimWire.observe(t, phase+boundary, p) || observedPacket
			} else if p.ID == server.IDPlayRespawn || p.ID == server.IDPlayCombatDeath {
				t.Fatalf("unexpected packet %#x during death frame sampling", p.ID)
			}
			if compactSaveLiteralToken(p, "death-frame-atomic") {
				snapshotRan = true
				victimWire.sampleEnd = len(victimWire.retirement)
			}
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok || key != "commands.scoreboard.players.get.success" {
				return
			}
			if !snapshotRan || len(args) < 2 || len(values) >= len(fields) || playerRotationTextBB(args[0]) != fields[len(values)] {
				t.Fatalf("out-of-order atomic sample with prior scores %v: %#v", values, args)
			}
			entry, _ := args[1].(map[string]any)
			score, ok := entry[""].(int32)
			if !ok {
				t.Fatalf("invalid sampled %s score: %#v", fields[len(values)], args)
			}
			values = append(values, score)
		}); err != nil {
			t.Fatal(err)
		}
		if tracking {
			if _, err := observer.WaitPacket(fence, func(p conformance.Packet) bool {
				if compactSaveLiteralToken(p, "death-frame-watcher-atomic") {
					watcherWire.sampleEnd = len(watcherWire.retirement)
					return true
				}
				observedPacket = watcherWire.observe(t, phase+" before atomic receipt", p) || observedPacket
				return false
			}); err != nil {
				t.Fatalf("%s watcher atomic receipt: %v", phase, err)
			}
		}
		if !snapshotRan || len(values) != len(fields) || values[0] < -32768 || values[1] < 0 || !tracking && values[3] < 0 {
			t.Fatalf("incomplete atomic sample, receipt %t scores %v", snapshotRan, values)
		}
		if values[6] != 0 || values[7] <= 0 {
			t.Fatalf("living observer has DeathTime %d and scaled Health %d", values[6], values[7])
		}
		got := deathFrameSample{
			age: values[0], health: values[1], victim: values[2], observer: values[3], world: values[4], deaths: values[5],
			observerAge: values[6], observerHealth: values[7],
		}
		if tracking && (ordinal == 1 || got != previousSample || observedPacket) {
			t.Logf("%s atomic state %+v", phase, got)
			previousSample = got
		}
		return got
	}
	living := sample()
	if tracking {
		// Wait for the observer's real destination chunk batch to reach its
		// stream. A loaded stationary join need not re-evaluate existing pairs.
		deadline := time.Now().Add(10 * time.Second)
		for !watcherWire.centerDelivered || living.observer < 0 {
			if time.Now().After(deadline) {
				t.Fatalf("watcher center chunk not delivered or no admitted frame: chunk seen %t, counters %+v", watcherWire.centerSeen, living)
			}
			living = sample()
		}
		const x = 2.5
		move := protocol.Buffer{}
		move.Double(x)
		move.Double(-60)
		move.Double(0.5)
		move.Byte(1)
		if err := observer.SendPacket(server.IDPlayMovePosSB, move.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err := observer.SendPacket(server.IDPlayClientTickEndSB, nil); err != nil {
			t.Fatal(err)
		}
		const moved = "death-frame-watcher-moved"
		command := fmt.Sprintf(`execute if entity @a[name=%s,nbt={Pos:[%gd,-60d,0.5d]}] run tellraw @s "%s"`, deathFrameObserver, x, moved)
		accepted := false
		for !accepted {
			if time.Now().After(deadline) {
				t.Fatalf("watcher movement to x=%g was not accepted, counters %+v", x, living)
			}
			if err := victim.Command(command); err != nil {
				t.Fatal(err)
			}
			fence, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := compactSaveFence(fence, victim, "death-frame-movement-checked", func(p conformance.Packet) {
				victimWire.observe(t, "watcher movement setup", p)
				accepted = accepted || compactSaveLiteralToken(p, moved)
			})
			cancel()
			if err != nil {
				t.Fatal(err)
			}
			living = sample()
		}
		t.Logf("accepted watcher movement to x=%g, victim tracks watcher eid=%d, watcher tracks victim eid=%d", x, victimWire.peerID, watcherWire.peerID)
		for victimWire.peerID == 0 || watcherWire.peerID == 0 || living.observer < 0 {
			if time.Now().After(deadline) {
				t.Fatalf("missing pre-death pairings or admitted observer frame: victim tracks watcher eid=%d, watcher tracks victim eid=%d, counters %+v", victimWire.peerID, watcherWire.peerID, living)
			}
			living = sample()
		}
		t.Log("both clients tracked their peer with world running")
		if err := victim.Command("tick freeze"); err != nil {
			t.Fatal(err)
		}
		var replies []conformance.Packet
		fence, cancel := context.WithTimeout(ctx, 10*time.Second)
		if err := compactSaveFence(fence, victim, "death-tracking-frozen", func(p conformance.Packet) {
			victimWire.observe(t, "freeze admission", p)
			if p.ID == server.IDPlaySystemChatCB {
				replies = append(replies, p)
			}
		}); err != nil {
			cancel()
			t.Fatal(err)
		}
		cancel()
		movingBorderReply(t, replies, "commands.tick.status.frozen")
		living = sample()
		if victimWire.peerID == 0 || watcherWire.peerID == 0 {
			t.Fatalf("pairing lost before kill under freeze: victim tracks watcher eid=%d, watcher tracks victim eid=%d", victimWire.peerID, watcherWire.peerID)
		}
		t.Log("both clients still tracked their peer at the frozen pre-death sample")
	}
	if living.age != 0 || living.health <= 0 || living.deaths != 0 || living.victim < 0 {
		t.Fatalf("victim lacks a fresh living body: %+v", living)
	}
	t.Logf("living frozen sample %+v", living)
	if err := victim.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	death := mixedWait(t, victim, func(p conformance.Packet) bool {
		if tracking {
			victimWire.observe(t, "after kill command", p)
		}
		return p.ID == server.IDPlayCombatDeath
	})
	id, err := protocol.NewPacketReader(death.Data).VarInt()
	if err != nil || id != victim.EntityID {
		t.Fatalf("Combat Death entity %d, error %v, want %d", id, err, victim.EntityID)
	}
	t.Logf("Combat Death for victim %d, raw %x", id, death.Data)
	if tracking {
		checkDeathTracking(t, ctx, victim, observer, &victimWire, &watcherWire, living, sample, respawnAge)
		return
	}

	checkDead := func(got deathFrameSample) {
		t.Helper()
		if got.health != 0 || got.deaths != 1 {
			t.Fatalf("sample lacks the once-killed body: %+v", got)
		}
	}
	window := func(label string, frozen bool) {
		t.Helper()
		const frames = 3
		const earlyDeathLimit = 20
		before := sample()
		checkDead(before)
		if frozen && before.world != living.world {
			t.Fatalf("world age changed before frozen sample: %d to %d", living.world, before.world)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			after := sample()
			checkDead(after)
			if frozen && after.world != before.world {
				t.Fatalf("world age changed during frozen sample: %d to %d", before.world, after.world)
			}
			observerFrames := after.observer - before.observer
			if observerFrames >= frames && (frozen || after.world > before.world) {
				deathAge := after.age - before.age
				victimFrames := after.victim - before.victim
				t.Logf("%s before %+v after %+v, DeathTime delta=%d, victim Play Time delta=%d, observer Play Time delta=%d, world age delta=%d",
					label, before, after, deathAge, victimFrames, observerFrames, after.world-before.world)
				elapsedSinceLiving := after.observer - living.observer
				if elapsedSinceLiving >= earlyDeathLimit {
					t.Skipf("%s samples left the early death window", label)
				}
				if before.age < 0 || after.age > elapsedSinceLiving || deathAge != observerFrames || victimFrames != observerFrames {
					t.Errorf("%s DeathTime %d→%d within %d frames since living, victim Play Time delta %d and observer delta %d", label, before.age, after.age, elapsedSinceLiving, victimFrames, observerFrames)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s frame witness did not advance: before %+v after %+v", label, before, after)
			}
		}
	}
	window("frozen", true)
	movingBorderReply(t, setup.command("tick unfreeze"), "commands.tick.status.running")
	window("unfrozen", false)
}

func checkDeathTracking(t *testing.T, ctx context.Context, victim, watcher *conformance.PlayClient, victimWire, watcherWire *deathTrackingTrace, living deathFrameSample, sample func() deathFrameSample, respawnAge int32) {
	t.Helper()
	const retirementAge = 20
	early := respawnAge < retirementAge
	stopTracking := deathTrackingPacket{server.IDPlayEntityEvent, victim.EntityID}
	removeWatcher := deathTrackingPacket{server.IDPlayRemoveEntity, watcher.EntityID}
	removeVictim := deathTrackingPacket{server.IDPlayRemoveEntity, victim.EntityID}
	wantVictim := []deathTrackingPacket{stopTracking, removeWatcher}
	wantWatcher := []deathTrackingPacket{stopTracking, removeVictim}
	checkRetirement := func(at deathFrameSample) {
		t.Helper()
		for _, stream := range []struct {
			trace *deathTrackingTrace
			want  []deathTrackingPacket
		}{{victimWire, wantVictim}, {watcherWire, wantWatcher}} {
			got := stream.trace.retirement[:stream.trace.sampleEnd]
			var want []deathTrackingPacket
			if at.age >= retirementAge {
				want = stream.want
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s stream at DeathTime %d: retirement packets %v, want %v", stream.trace.role, at.age, got, want)
			}
		}
	}
	first := sample()
	if first.age < 0 || first.age >= retirementAge {
		t.Fatalf("first dead sample missed the pre-retirement window: %+v", first)
	}
	t.Logf("first dead sample %+v", first)
	previous := first
	deadline := time.Now().Add(10 * time.Second)
	for got := first; ; got = sample() {
		elapsed := got.observer - first.observer
		if got.world != living.world || got.health != 0 || got.deaths != 1 || elapsed < 0 ||
			got.age-first.age != elapsed || got.victim-first.victim != elapsed {
			t.Fatalf("unexpected frozen death counters: living %+v, first dead %+v, current %+v", living, first, got)
		}
		checkRetirement(got)
		if previous.age < retirementAge && got.age >= retirementAge {
			t.Logf("age-20 tracking bracket: before %+v, after %+v", previous, got)
		}
		previous = got
		if got.age >= respawnAge {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("living observer did not witness death age %d: first %+v, last %+v", respawnAge, first, got)
		}
	}
	var victimReturn, watcherReturn []deathTrackingPacket
	if early {
		if previous.age >= retirementAge || victimWire.peerID != watcher.EntityID || watcherWire.peerID != victim.EntityID {
			t.Fatalf("early request requires a paired dead body: sample %+v, victim tracks %d, watcher tracks %d", previous, victimWire.peerID, watcherWire.peerID)
		}
		victimReturn = []deathTrackingPacket{removeWatcher}
		watcherReturn = []deathTrackingPacket{removeVictim}
	} else if victimWire.peerID != 0 || watcherWire.peerID != 0 {
		t.Fatalf("late dead body re-paired: victim tracks %d, watcher tracks %d", victimWire.peerID, watcherWire.peerID)
	}
	t.Logf("frozen sample before the respawn request %+v", previous)
	victimSpawns, watcherSpawns := victimWire.peerSpawns, watcherWire.peerSpawns
	victimEnd, watcherEnd := victimWire.sampleEnd, watcherWire.sampleEnd
	if err := victim.SendPacket(server.IDPlayClientStatusSB, []byte{0}); err != nil {
		t.Fatalf("one respawn request: %v", err)
	}
	var respawns, positions int
	var health float32
	reply, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := victim.WaitPacket(reply, func(p conformance.Packet) bool {
		victimWire.observe(t, "after one respawn request", p)
		switch p.ID {
		case server.IDPlayRespawn:
			if got := victimWire.retirement[victimEnd:]; !slices.Equal(got, victimReturn) {
				t.Fatalf("victim tracking packets before Respawn %v, want %v", got, victimReturn)
			}
			respawns++
			victimWire.centerSeen = false
			victimWire.centerDelivered = false
		case server.IDPlaySyncPos:
			if respawns != 1 {
				t.Fatalf("respawn position before one Respawn, got %d Respawn packets", respawns)
			}
			positions++
			checkAnchorSync(t, "respawn position", p.Data, [3]float64{0.5, -60, 0.5}, 0, 0)
		case server.IDPlaySetHealth:
			health = decodeFractionalPlayerHealth(t, p)
		}
		return health > 0
	})
	if err != nil || respawns != 1 || positions != 1 || health != 20 {
		t.Fatalf("one respawn request: Respawn packets %d, position packets %d, Health %g, read result %v", respawns, positions, health, err)
	}

	checkAlive := func(post deathFrameSample) {
		t.Helper()
		if post.world != living.world || post.age != 0 || post.health != 20000 || post.deaths != 1 {
			t.Fatalf("unexpected frozen counters after the one respawn request: %+v", post)
		}
	}
	waitFrames := func(label string) {
		t.Helper()
		const frames = 4
		first := sample()
		checkAlive(first)
		deadline := time.Now().Add(10 * time.Second)
		for post := first; ; post = sample() {
			checkAlive(post)
			if post.observer-first.observer >= frames {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s observer frames did not advance: before %+v, after %+v", label, first, post)
			}
		}
	}
	checkPairing := func(label string, victimPaired bool) {
		t.Helper()
		if got := victimWire.retirement[victimEnd:]; !slices.Equal(got, victimReturn) {
			t.Errorf("%s victim tracking removals and events %v, want %v", label, got, victimReturn)
		}
		if got := watcherWire.retirement[watcherEnd:]; !slices.Equal(got, watcherReturn) {
			t.Errorf("%s watcher tracking removals and events %v, want %v", label, got, watcherReturn)
		}
		wantVictimID, wantVictimSpawns := int32(0), victimSpawns
		if victimPaired {
			wantVictimID, wantVictimSpawns = watcher.EntityID, victimSpawns+1
		}
		if victimWire.peerID != wantVictimID || victimWire.peerSpawns != wantVictimSpawns {
			t.Errorf("%s victim tracks %d with %d peer spawns, want %d with %d",
				label, victimWire.peerID, victimWire.peerSpawns, wantVictimID, wantVictimSpawns)
		}
		// With exactly one fresh spawn and the expected removal count,
		// the watcher can hold this pair only if the spawn came last.
		if watcherWire.peerID != victim.EntityID || watcherWire.peerSpawns != watcherSpawns+1 {
			t.Errorf("%s watcher tracks %d with %d peer spawns, want %d with %d",
				label, watcherWire.peerID, watcherWire.peerSpawns, victim.EntityID, watcherSpawns+1)
		}
	}
	deadline = time.Now().Add(10 * time.Second)
	for !victimWire.centerDelivered {
		if time.Now().After(deadline) {
			t.Fatal("respawn center chunk batch was not acknowledged")
		}
		checkAlive(sample())
	}
	waitFrames("destination chunk")
	checkPairing("after destination chunk batch", false)

	if err := victim.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
	waitFrames("Player Loaded")
	checkPairing("after Player Loaded", false)

	var move protocol.Buffer
	var movePacket int32
	var expectedPose string
	if early {
		movePacket = server.IDPlayMovePosSB
		move.Double(1.5)
		move.Double(-60)
		move.Double(0.5)
		expectedPose = "Pos:[1.5d,-60d,0.5d]"
	} else {
		movePacket = server.IDPlayMoveRotSB
		move.Float(15)
		move.Float(0)
		expectedPose = "Pos:[0.5d,-60d,0.5d],Rotation:[15f,0f]"
	}
	move.Byte(1)
	if err := victim.SendPacket(movePacket, move.Bytes()); err != nil {
		t.Fatal(err)
	}
	const moved = "death-tracking-move-accepted"
	command := fmt.Sprintf(`execute if entity @s[nbt={%s}] run tellraw @s "%s"`, expectedPose, moved)
	deadline = time.Now().Add(10 * time.Second)
	for accepted := false; !accepted; {
		if time.Now().After(deadline) {
			t.Fatalf("respawn movement was not accepted with %s", expectedPose)
		}
		if err := victim.Command(command); err != nil {
			t.Fatal(err)
		}
		fence, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := compactSaveFence(fence, victim, "death-tracking-move-checked", func(p conformance.Packet) {
			victimWire.observe(t, "after respawn movement", p)
			accepted = accepted || compactSaveLiteralToken(p, moved)
		})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		checkAlive(sample())
	}
	waitFrames("accepted movement")
	checkPairing("after accepted movement", true)
}

type deathTrackingPacket struct {
	packet int32
	entity int32
}

type deathTrackingTrace struct {
	role            string
	ids             map[int32]string
	peerID          int32
	peerSpawns      int
	centerSeen      bool
	centerDelivered bool
	retirement      []deathTrackingPacket
	sampleEnd       int
}

func (trace *deathTrackingTrace) name(id int32) string {
	if role := trace.ids[id]; role != "" {
		return role
	}
	return "unrelated"
}

func (trace *deathTrackingTrace) observe(t *testing.T, phase string, p conformance.Packet) bool {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlayChunkData:
		x, xErr := r.Int()
		z, zErr := r.Int()
		if xErr != nil || zErr != nil {
			t.Fatalf("malformed Chunk Data coordinates: %v %v", xErr, zErr)
		}
		if phase == "opening" && !trace.centerSeen {
			t.Logf("%s %s chunk data for %d,%d", phase, trace.role, x, z)
		}
		if x != 0 || z != 0 || trace.centerSeen {
			return false
		}
		trace.centerSeen = true
		t.Logf("%s %s received center chunk 0,0", phase, trace.role)
	case server.IDPlayChunkBatchDone:
		if !trace.centerSeen || trace.centerDelivered {
			return false
		}
		trace.centerDelivered = true
		t.Logf("%s %s acknowledged the center chunk batch, raw %x", phase, trace.role, p.Data)
	case server.IDPlaySpawnEntity:
		id, idErr := r.VarInt()
		uuid, uuidErr := r.UUID()
		kind, kindErr := r.VarInt()
		if idErr != nil || uuidErr != nil || kindErr != nil {
			t.Fatalf("%s %s malformed Spawn Entity %x: %v %v %v", phase, trace.role, p.Data, idErr, uuidErr, kindErr)
		}
		subject := "unrelated"
		switch uuid {
		case server.OfflineUUID(deathFrameVictim):
			subject = "victim"
		case server.OfflineUUID(deathFrameObserver):
			subject = "watcher"
		}
		if subject != "unrelated" {
			trace.ids[id] = subject
			if subject != trace.role {
				trace.peerID = id
				trace.peerSpawns++
			}
		}
		t.Logf("%s %s spawn %s entity %d type %d UUID %x raw %x", phase, trace.role, subject, id, kind, uuid, p.Data)
	case server.IDPlayRemoveEntity:
		n, err := r.VarInt()
		if err != nil || n < 0 || int(n) > r.Remaining() {
			t.Fatalf("%s %s malformed Remove Entities %x: count %d, error %v", phase, trace.role, p.Data, n, err)
		}
		var removed []string
		for range n {
			id, err := r.VarInt()
			if err != nil {
				t.Fatalf("%s %s malformed Remove Entities entry in %x: %v", phase, trace.role, p.Data, err)
			}
			subject := trace.name(id)
			if subject != "unrelated" {
				trace.retirement = append(trace.retirement, deathTrackingPacket{p.ID, id})
			}
			if id == trace.peerID {
				trace.peerID = 0
			}
			removed = append(removed, fmt.Sprintf("%s:%d", subject, id))
		}
		if r.Remaining() != 0 {
			t.Fatalf("%s %s Remove Entities trailing bytes in %x", phase, trace.role, p.Data)
		}
		t.Logf("%s %s remove %v raw %x", phase, trace.role, removed, p.Data)
	case server.IDPlayEntityEvent:
		id, idErr := r.Int()
		code, codeErr := r.Byte()
		if idErr != nil || codeErr != nil || r.Remaining() != 0 {
			t.Fatalf("%s %s malformed Entity Event %x: %v %v", phase, trace.role, p.Data, idErr, codeErr)
		}
		subject := trace.name(id)
		if code == 60 && subject != "unrelated" {
			trace.retirement = append(trace.retirement, deathTrackingPacket{p.ID, id})
		}
		t.Logf("%s %s event %d on %s entity %d raw %x", phase, trace.role, code, subject, id, p.Data)
	case server.IDPlayEntityMetadata:
		id, err := r.VarInt()
		if err != nil {
			t.Fatalf("%s %s malformed Entity Metadata %x: %v", phase, trace.role, p.Data, err)
		}
		subject := trace.name(id)
		if subject == "unrelated" {
			return false
		}
		t.Logf("%s %s metadata for %s entity %d raw %x", phase, trace.role, subject, id, p.Data)
	case server.IDPlayRespawn, server.IDPlayCombatDeath, server.IDPlaySyncPos, server.IDPlaySetHealth, server.IDPlayDisconnect:
		t.Logf("%s %s packet %#x body %x", phase, trace.role, p.ID, p.Data)
	default:
		return false
	}
	return true
}
