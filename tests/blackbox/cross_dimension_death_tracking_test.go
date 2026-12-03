//go:build blackbox

package blackbox

import (
	"context"
	"encoding/binary"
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

const (
	crossDeathVictim  = "CrossVictim"
	crossDeathOrigin  = "CrossOrigin"
	crossDeathArrival = "CrossArrival"
	crossDeathAnchor  = "CrossAnchor"
	crossDeathNether  = "minecraft:the_nether"
	crossDeathWorld   = "minecraft:overworld"
)

var crossDeathFields = [...]string{"Age", "Health", "Kills", "Victim", "Origin", "Arrival", "Overworld", "Nether", "OriginHP", "ArrivalHP"}

type crossDeathSample struct {
	age, health, kills int32
	play               [3]int32
	clock              [2]int32
	watcherHealth      [2]int32
}

// TestCrossDimensionDeathTrackingParity verifies the early death return
// on the returning player's and both dimensions' observer connections.
func TestCrossDimensionDeathTrackingParity(t *testing.T) {
	runCrossDimensionDeathTracking(t, 4)
}

// TestLateCrossDimensionDeathTrackingParity verifies the death return
// after both Overworld pairings retired on the admitted frame.
func TestLateCrossDimensionDeathTrackingParity(t *testing.T) {
	runCrossDimensionDeathTracking(t, 32)
}

func runCrossDimensionDeathTracking(t *testing.T, requestAge int32) {
	t.Helper()
	goWorld := t.TempDir()
	names := []string{crossDeathVictim, crossDeathOrigin, crossDeathArrival}
	files := map[string]string{"ops.json": opsJSONFor(names...)}
	commands := []string{
		"scoreboard players set Age CrossDeath -40000",
		"execute if data entity @s DeathTime store result score Age CrossDeath run data get entity @s DeathTime",
		"execute store result score Health CrossDeath run data get entity @s Health 1000",
		"scoreboard players set Kills CrossDeath 0",
		"execute if score @s CrossKills matches 0.. run scoreboard players operation Kills CrossDeath = @s CrossKills",
		"execute in " + crossDeathWorld + " store result score Overworld CrossDeath run time query gametime",
		"execute in " + crossDeathNether + " store result score Nether CrossDeath run time query gametime",
		"execute store result score OriginHP CrossDeath run data get entity " + crossDeathOrigin + " Health 1000",
		"execute store result score ArrivalHP CrossDeath run data get entity " + crossDeathArrival + " Health 1000",
	}
	for i, field := range []string{"Victim", "Origin", "Arrival"} {
		commands = append(commands,
			"scoreboard players set "+field+" CrossDeath -1",
			"scoreboard players operation "+field+" CrossDeath = "+names[i]+" CrossPlay")
	}
	for _, name := range names {
		commands = append(commands, "tellraw "+name+` "cross-death-atomic"`)
	}
	for rel, body := range map[string]string{
		"pack.mcmeta": `{"pack":{"description":"cross-dimension death wire witness","min_format":107,"max_format":107}}`,
		"data/crossdeath/function/snapshot.mcfunction": strings.Join(commands, "\n") + "\n",
	} {
		path := filepath.Join("datapacks", "crossdeath", rel)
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
		for _, name := range names {
			s.SetOpLevel(name, 4)
		}
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) { checkCrossDimensionDeathTracking(t, target.addr, requestAge) })
	}
}

type crossDeathPairPacket struct {
	packet, id int32
	subject    string
}

type crossDeathWire struct {
	client           *conformance.PlayClient
	name, dimension  string
	ids              map[int32]string
	names            map[[16]byte]string
	pairs            map[string]int32
	spawns           map[string]int
	centerSeen       bool
	centerBatchAcked bool
	lastHealth       float32
	respawns         int
	tracking         []crossDeathPairPacket
	sampleEnd        int
}

func (w *crossDeathWire) read(t *testing.T, ctx context.Context, phase string, match func(conformance.Packet) bool) conformance.Packet {
	t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	p, err := w.client.WaitPacket(deadline, func(p conformance.Packet) bool {
		w.observe(t, phase, p)
		return match(p)
	})
	if err != nil {
		t.Fatalf("%s %s packet receipt: %v", phase, w.name, err)
	}
	return p
}

func (w *crossDeathWire) command(t *testing.T, ctx context.Context, command string) []conformance.Packet {
	t.Helper()
	if err := w.client.Command(command); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var replies []conformance.Packet
	if err := compactSaveFence(deadline, w.client, "cross-death-command-fence", func(p conformance.Packet) {
		w.observe(t, command, p)
		if p.ID == server.IDPlaySystemChatCB {
			replies = append(replies, p)
		}
	}); err != nil {
		t.Fatalf("%s command %q: %v", w.name, command, err)
	}
	return replies
}

func (w *crossDeathWire) observe(t *testing.T, phase string, p conformance.Packet) {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlaySpawnEntity:
		id, idErr := r.VarInt()
		uuid, uuidErr := r.UUID()
		kind, kindErr := r.VarInt()
		if idErr != nil || uuidErr != nil || kindErr != nil {
			t.Fatalf("invalid Spawn Entity body %x", p.Data)
		}
		if name := w.names[uuid]; name != "" {
			w.ids[id] = name
			w.pairs[name] = id
			w.spawns[name]++
			w.tracking = append(w.tracking, crossDeathPairPacket{p.ID, id, name})
			t.Logf("%s %s in %s spawn %s id=%d UUID=%x type=%d raw=%x", phase, w.name, w.dimension, name, id, uuid, kind, p.Data)
		}
	case server.IDPlayRemoveEntity:
		count, err := r.VarInt()
		if err != nil || count < 0 || int(count) > r.Remaining() {
			t.Fatalf("invalid Remove Entities body %x", p.Data)
		}
		for range count {
			id, err := r.VarInt()
			if err != nil {
				t.Fatalf("invalid Remove Entities entry in %x", p.Data)
			}
			if name := w.ids[id]; name != "" {
				if w.pairs[name] == id {
					delete(w.pairs, name)
				}
				w.tracking = append(w.tracking, crossDeathPairPacket{p.ID, id, name})
				t.Logf("%s %s in %s remove %s id=%d raw=%x", phase, w.name, w.dimension, name, id, p.Data)
			}
		}
		if r.Remaining() != 0 {
			t.Fatalf("trailing Remove Entities bytes in %x", p.Data)
		}
	case server.IDPlayEntityEvent:
		id, idErr := r.Int()
		event, eventErr := r.Byte()
		if idErr != nil || eventErr != nil || r.Remaining() != 0 {
			t.Fatalf("invalid Entity Event body %x", p.Data)
		}
		if name := w.ids[id]; name != "" {
			if event == 60 {
				w.tracking = append(w.tracking, crossDeathPairPacket{p.ID, id, name})
			}
			t.Logf("%s %s in %s event %d for %s id=%d raw=%x", phase, w.name, w.dimension, event, name, id, p.Data)
		}
	case server.IDPlayRespawn:
		arrival := decodeRespawnBlackbox(t, w.name, p.Data)
		t.Logf("%s %s Respawn %s→%s data-kept=%d raw=%x", phase, w.name, w.dimension, arrival.dim, arrival.dataKept, p.Data)
		w.dimension = arrival.dim
		w.respawns++
		clear(w.pairs)
		w.centerSeen, w.centerBatchAcked = false, false
		w.lastHealth = 0
	case server.IDPlayChunkData:
		x, xErr := r.Int()
		z, zErr := r.Int()
		if xErr != nil || zErr != nil {
			t.Fatalf("invalid chunk column coordinates: %v/%v", xErr, zErr)
		}
		if w.dimension == crossDeathNether && x == 0 && z == -1 && !w.centerSeen {
			w.centerSeen = true
			t.Logf("%s %s received Nether column (0,-1)", phase, w.name)
		}
	case server.IDPlayChunkBatchDone:
		if w.centerSeen && !w.centerBatchAcked {
			w.centerBatchAcked = true // PlayClient acknowledges before returning this packet.
			t.Logf("%s %s acknowledged its Nether center batch raw=%x", phase, w.name, p.Data)
		}
	case server.IDPlaySetHealth:
		health, err := r.Float()
		if err != nil {
			t.Fatalf("invalid Set Health body %x", p.Data)
		}
		w.lastHealth = health
		t.Logf("%s %s in %s health=%g raw=%x", phase, w.name, w.dimension, health, p.Data)
	case server.IDPlaySyncPos, server.IDPlayCombatDeath:
		t.Logf("%s %s in %s packet %#x raw=%x", phase, w.name, w.dimension, p.ID, p.Data)
	}
}

func checkCrossDimensionDeathTracking(t *testing.T, addr string, requestAge int32) {
	t.Helper()
	const retirementAge = 20
	late := requestAge >= retirementAge
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	ids := make(map[int32]string)
	byUUID := make(map[[16]byte]string)
	for _, name := range []string{crossDeathVictim, crossDeathOrigin, crossDeathArrival, crossDeathAnchor} {
		byUUID[server.OfflineUUID(name)] = name
	}
	open := func(name string) *crossDeathWire {
		c := compactSaveOpen(t, ctx, addr, 776, name)
		ids[c.EntityID] = name
		t.Logf("Play Login %s id=%d UUID=%x", name, c.EntityID, server.OfflineUUID(name))
		w := &crossDeathWire{client: c, name: name, dimension: crossDeathWorld, ids: ids, names: byUUID,
			pairs: make(map[string]int32), spawns: make(map[string]int)}
		for _, p := range c.InitialPackets() {
			w.observe(t, "opening", p)
		}
		return w
	}
	victim, origin, arrival := open(crossDeathVictim), open(crossDeathOrigin), open(crossDeathArrival)
	apply := func(cmd, response string) {
		t.Helper()
		movingBorderReply(t, victim.command(t, ctx, cmd), response)
	}
	requirePose := func(w *crossDeathWire, dimension, predicate, token string) {
		t.Helper()
		cmd := fmt.Sprintf(`execute if dimension %s if entity @s[nbt={%s}] run tellraw @s "%s"`, dimension, predicate, token)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			for _, p := range w.command(t, ctx, cmd) {
				if compactSaveLiteralToken(p, token) {
					t.Logf("%s %s in %s confirmed %s", token, w.name, dimension, predicate)
					return
				}
			}
		}
		t.Fatalf("%s %s did not confirm %s in %s", token, w.name, predicate, dimension)
	}
	awaitPosition := func(w *crossDeathWire, label string, want [3]float64) conformance.Packet {
		t.Helper()
		return w.read(t, ctx, label, func(p conformance.Packet) bool {
			if p.ID != server.IDPlaySyncPos {
				return false
			}
			x, y, z, ok := parseSyncPos(p.Data)
			return ok && [3]float64{x, y, z} == want
		})
	}
	move := func(w *crossDeathWire, x, y, z float64) {
		t.Helper()
		var b protocol.Buffer
		b.Double(x)
		b.Double(y)
		b.Double(z)
		b.Byte(1)
		mixedSend(t, w.client, server.IDPlayMovePosSB, b.Bytes())
	}

	apply("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
	apply("gamerule minecraft:immediate_respawn false", "commands.gamerule.set")
	apply("scoreboard objectives add CrossDeath dummy", "commands.scoreboard.objectives.add.success")
	apply("scoreboard objectives add CrossPlay minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
	apply("scoreboard objectives add CrossKills deathCount", "commands.scoreboard.objectives.add.success")
	apply("execute in "+crossDeathNether+" run forceload add 12 -9", "commands.forceload.added.single")
	apply("execute in "+crossDeathNether+" run fill 12 200 -9 15 200 -9 minecraft:stone", "commands.fill.success")
	if err := arrival.client.Command("execute in " + crossDeathNether + " run tp @s 14.5 201 -8.5 0 0"); err != nil {
		t.Fatal(err)
	}
	arrival.read(t, ctx, "watcher dimension transfer", func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	if arrival.dimension != crossDeathNether {
		t.Fatalf("watcher dimension %s, want Nether", arrival.dimension)
	}
	awaitPosition(arrival, "watcher arrival", [3]float64{14.5, 201, -8.5})
	if !arrival.centerBatchAcked {
		arrival.read(t, ctx, "watcher terrain", func(p conformance.Packet) bool { return arrival.centerBatchAcked })
	}
	mixedSend(t, arrival.client, server.IDPlayPlayerLoadedSB, nil)
	requirePose(arrival, crossDeathNether, "Pos:[14.5d,201d,-8.5d]", "cross-death-nether-watcher-ready")
	anchor := server.OfflineUUID(crossDeathAnchor)
	uuidNBT := fmt.Sprintf("[I;%d,%d,%d,%d]",
		int32(binary.BigEndian.Uint32(anchor[0:4])), int32(binary.BigEndian.Uint32(anchor[4:8])),
		int32(binary.BigEndian.Uint32(anchor[8:12])), int32(binary.BigEndian.Uint32(anchor[12:16])))
	apply("execute in "+crossDeathNether+" run summon minecraft:armor_stand 15.5 201 -8.5 {NoGravity:1b,UUID:"+uuidNBT+"}", "commands.summon.success")
	arrival.read(t, ctx, "Nether local tracker control", func(p conformance.Packet) bool { return arrival.pairs[crossDeathAnchor] != 0 })
	spawn := savedWorldSpawn{dimension: crossDeathNether, pos: [3]int32{12, 203, -9}, yaw: -137.5, pitch: 23.25}
	apply(spawn.command(), "commands.setworldspawn.success")
	if err := victim.client.Command("tp @s 0.5 -60 0.5 22.5 -11.25"); err != nil {
		t.Fatal(err)
	}
	awaitPosition(victim, "Overworld death pose", [3]float64{0.5, -60, 0.5})
	requirePose(victim, crossDeathWorld, "Pos:[0.5d,-60d,0.5d]", "cross-death-victim-ready")
	move(origin, 2.5, -60, 0.5)
	mixedSend(t, origin.client, server.IDPlayClientTickEndSB, nil)
	requirePose(origin, crossDeathWorld, "Pos:[2.5d,-60d,0.5d]", "cross-death-overworld-watcher-ready")

	var ordinal int
	sample := func() crossDeathSample {
		t.Helper()
		ordinal++
		phase := fmt.Sprintf("atomic sample %d", ordinal)
		if err := victim.client.Command("function crossdeath:snapshot"); err != nil {
			t.Fatal(err)
		}
		for _, field := range crossDeathFields {
			if err := victim.client.Command("scoreboard players get " + field + " CrossDeath"); err != nil {
				t.Fatal(err)
			}
		}
		var values []int32
		sampled := false
		deadline, stop := context.WithTimeout(ctx, 12*time.Second)
		defer stop()
		if err := compactSaveFence(deadline, victim.client, "cross-death-sample-complete", func(p conformance.Packet) {
			edge := " before marker"
			if sampled {
				edge = " after marker"
			}
			victim.observe(t, phase+edge, p)
			if compactSaveLiteralToken(p, "cross-death-atomic") {
				sampled = true
				victim.sampleEnd = len(victim.tracking)
			}
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok || key != "commands.scoreboard.players.get.success" {
				return
			}
			if !sampled || len(args) < 2 || len(values) >= len(crossDeathFields) || playerRotationTextBB(args[0]) != crossDeathFields[len(values)] {
				t.Fatalf("%s out-of-order score %v after %v", phase, args, values)
			}
			node, _ := args[1].(map[string]any)
			score, ok := node[""].(int32)
			if !ok {
				t.Fatalf("%s invalid score %v", phase, args)
			}
			values = append(values, score)
		}); err != nil {
			t.Fatal(err)
		}
		for _, w := range []*crossDeathWire{origin, arrival} {
			w.read(t, ctx, phase+" before marker", func(p conformance.Packet) bool {
				return compactSaveLiteralToken(p, "cross-death-atomic")
			})
			w.sampleEnd = len(w.tracking)
		}
		if !sampled || len(values) != len(crossDeathFields) {
			t.Fatalf("%s incomplete score receipt %v", phase, values)
		}
		return crossDeathSample{age: values[0], health: values[1], kills: values[2],
			play: [3]int32{values[3], values[4], values[5]}, clock: [2]int32{values[6], values[7]},
			watcherHealth: [2]int32{values[8], values[9]}}
	}
	logState := func(label string, got crossDeathSample) {
		t.Helper()
		t.Logf("%s counters %+v, victim %s wire health=%g pairs=%v spawns=%v, origin %s pairs=%v spawns=%v, arrival %s pairs=%v spawns=%v",
			label, got, victim.dimension, victim.lastHealth, victim.pairs, victim.spawns, origin.dimension, origin.pairs, origin.spawns,
			arrival.dimension, arrival.pairs, arrival.spawns)
	}
	paired := func(got crossDeathSample) bool {
		return victim.pairs[crossDeathOrigin] == origin.client.EntityID &&
			origin.pairs[crossDeathVictim] == victim.client.EntityID &&
			len(victim.pairs) == 1 && len(origin.pairs) == 1 &&
			len(arrival.pairs) == 1 && arrival.pairs[crossDeathAnchor] != 0 &&
			got.play[0] >= 0 && got.play[1] >= 0 && got.play[2] >= 0
	}
	deadline := time.Now().Add(12 * time.Second)
	for got := sample(); !paired(got); got = sample() {
		if time.Now().After(deadline) {
			logState("pre-death setup", got)
			t.Fatal("missing reciprocal Overworld spawn, Nether tracker control, or admitted player frames")
		}
	}

	apply("tick freeze", "commands.tick.status.frozen")
	living := sample()
	if !paired(living) || living.age != 0 || living.health <= 0 || living.kills != 0 {
		logState("frozen living state", living)
		t.Fatal("pre-death fixture did not stay paired under world freeze")
	}
	logState("frozen living state", living)
	victimStart, originStart, arrivalStart := victim.sampleEnd, origin.sampleEnd, arrival.sampleEnd
	victimRespawns, originRespawns, arrivalRespawns := victim.respawns, origin.respawns, arrival.respawns
	anchorID := arrival.pairs[crossDeathAnchor]
	checkFrozen := func(got crossDeathSample) {
		t.Helper()
		if got.clock != living.clock || got.watcherHealth[0] <= 0 || got.watcherHealth[1] <= 0 {
			t.Fatalf("frozen clocks or watcher life changed: pre-death %+v, now %+v", living, got)
		}
	}
	if err := victim.client.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	death := victim.read(t, ctx, "after kill", func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
	id, err := protocol.NewPacketReader(death.Data).VarInt()
	if err != nil || id != victim.client.EntityID {
		t.Fatalf("Combat Death id=%d, error %v, want %d", id, err, victim.client.EntityID)
	}
	removeOrigin := crossDeathPairPacket{server.IDPlayRemoveEntity, origin.client.EntityID, crossDeathOrigin}
	removeVictim := crossDeathPairPacket{server.IDPlayRemoveEntity, victim.client.EntityID, crossDeathVictim}
	age20Event := crossDeathPairPacket{server.IDPlayEntityEvent, victim.client.EntityID, crossDeathVictim}
	deadline = time.Now().Add(10 * time.Second)
	previous := living
	for got := sample(); ; got = sample() {
		checkFrozen(got)
		if got.age < 0 || got.age > requestAge || got.health != 0 || got.kills != 1 {
			t.Fatalf("did not observe the dead body at or before DeathTime %d: %+v", requestAge, got)
		}
		var wantVictim, wantOrigin []crossDeathPairPacket
		if got.age >= retirementAge {
			wantVictim = []crossDeathPairPacket{age20Event, removeOrigin}
			wantOrigin = []crossDeathPairPacket{age20Event, removeVictim}
		}
		for _, stream := range []struct {
			wire  *crossDeathWire
			start int
			want  []crossDeathPairPacket
		}{{victim, victimStart, wantVictim}, {origin, originStart, wantOrigin}, {arrival, arrivalStart, nil}} {
			if packets := stream.wire.tracking[stream.start:stream.wire.sampleEnd]; !slices.Equal(packets, stream.want) {
				t.Fatalf("%s DeathTime %d tracking packets %v, want %v", stream.wire.name, got.age, packets, stream.want)
			}
		}
		if previous.age < retirementAge && got.age >= retirementAge {
			t.Logf("age-20 Overworld tracking bracket: before %+v, after %+v", previous, got)
		}
		previous = got
		if got.age == requestAge {
			if late {
				if len(victim.pairs) != 0 || len(origin.pairs) != 0 {
					t.Fatalf("late request started with nonempty origin tracking: victim %v, origin %v", victim.pairs, origin.pairs)
				}
				victimStart, originStart, arrivalStart = victim.sampleEnd, origin.sampleEnd, arrival.sampleEnd
			} else if victim.pairs[crossDeathOrigin] != origin.client.EntityID || origin.pairs[crossDeathVictim] != victim.client.EntityID {
				t.Fatalf("early request started without both Overworld pairs: victim %v, origin %v", victim.pairs, origin.pairs)
			}
			logState("before the one respawn request", got)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("DeathTime did not reach the request frame: %+v", got)
		}
	}

	var wantVictimReturn, wantOriginReturn []crossDeathPairPacket
	if !late {
		wantVictimReturn = []crossDeathPairPacket{removeOrigin}
		wantOriginReturn = []crossDeathPairPacket{removeVictim}
	}
	mixedSend(t, victim.client, server.IDPlayClientStatusSB, []byte{0})
	respawn := victim.read(t, ctx, "one respawn request", func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	if got := victim.tracking[victimStart:]; !slices.Equal(got, wantVictimReturn) {
		t.Errorf("victim tracking packets before dimension Respawn %v, want %v", got, wantVictimReturn)
	}
	info := decodeRespawnBlackbox(t, "cross-dimension death return", respawn.Data)
	if info.dim != crossDeathNether || info.dimType != 3 || info.mode != server.GameModeAdventure || !info.deathLoc || info.dataKept != 0 {
		t.Fatalf("unexpected cross-dimension death Respawn %+v", info)
	}
	deathAt := [3]int32{0, -60, 0}
	checkLastDeathLocation(t, respawn, &deathAt)
	position := awaitPosition(victim, "Nether death arrival", [3]float64{12.5, 201, -8.5})
	checkAnchorSync(t, "Nether death arrival", position.Data, [3]float64{12.5, 201, -8.5}, spawn.yaw, spawn.pitch)
	if !victim.centerBatchAcked {
		victim.read(t, ctx, "returning center chunk acknowledgment", func(p conformance.Packet) bool { return victim.centerBatchAcked })
	}
	window := func(label string) {
		t.Helper()
		first := sample()
		deadline := time.Now().Add(10 * time.Second)
		for got := first; ; got = sample() {
			checkFrozen(got)
			if got.age != 0 || got.health != 20000 || got.kills != 1 {
				t.Fatalf("%s healthy replacement receipt %+v", label, got)
			}
			if got.play[1]-first.play[1] >= 6 && got.play[2]-first.play[2] >= 6 {
				logState(label, got)
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s living watcher Play Time failed to advance: first %+v, last %+v", label, first, got)
			}
		}
	}
	checkPairing := func(label string, afterMove bool) {
		t.Helper()
		if victim.respawns != victimRespawns+1 || origin.respawns != originRespawns || arrival.respawns != arrivalRespawns {
			t.Errorf("%s unexpected Respawn counts: victim %d, origin %d, arrival %d", label, victim.respawns, origin.respawns, arrival.respawns)
		}
		if victim.dimension != crossDeathNether || origin.dimension != crossDeathWorld || arrival.dimension != crossDeathNether || victim.lastHealth != 20 {
			t.Errorf("%s victim %s wire Health %g, origin %s, arrival %s", label, victim.dimension, victim.lastHealth, origin.dimension, arrival.dimension)
		}
		if got := origin.tracking[originStart:]; !slices.Equal(got, wantOriginReturn) || len(origin.pairs) != 0 {
			t.Errorf("%s origin tracking %v and pairs %v, want %v and an empty view", label, got, origin.pairs, wantOriginReturn)
		}
		spawnVictim := crossDeathPairPacket{server.IDPlaySpawnEntity, victim.client.EntityID, crossDeathVictim}
		if got := arrival.tracking[arrivalStart:]; !slices.Equal(got, []crossDeathPairPacket{spawnVictim}) ||
			len(arrival.pairs) != 2 || arrival.pairs[crossDeathVictim] != victim.client.EntityID || arrival.pairs[crossDeathAnchor] != anchorID {
			t.Errorf("%s Nether watcher tracking %v and pairs %v, want only %v with its original anchor", label, got, arrival.pairs, spawnVictim)
		}
		got := victim.tracking[victimStart:]
		if !afterMove {
			if !slices.Equal(got, wantVictimReturn) || len(victim.pairs) != 0 {
				t.Errorf("%s victim tracking %v and pairs %v, want %v and an empty view", label, got, victim.pairs, wantVictimReturn)
			}
			return
		}
		spawnWatcher := crossDeathPairPacket{server.IDPlaySpawnEntity, arrival.client.EntityID, crossDeathArrival}
		spawnAnchor := crossDeathPairPacket{server.IDPlaySpawnEntity, anchorID, crossDeathAnchor}
		prefix := len(wantVictimReturn)
		if len(got) != prefix+2 || !slices.Equal(got[:prefix], wantVictimReturn) ||
			!slices.Contains(got[prefix:], spawnWatcher) || !slices.Contains(got[prefix:], spawnAnchor) ||
			len(victim.pairs) != 2 || victim.pairs[crossDeathArrival] != arrival.client.EntityID || victim.pairs[crossDeathAnchor] != anchorID {
			t.Errorf("%s victim tracking %v and pairs %v, want %v followed by %v and %v", label, got, victim.pairs, wantVictimReturn, spawnWatcher, spawnAnchor)
		}
	}
	window("destination chunk acknowledged")
	checkPairing("after chunk acknowledgment", false)
	t.Log("sending one returning Player Loaded")
	mixedSend(t, victim.client, server.IDPlayPlayerLoadedSB, nil)
	window("after returning Player Loaded")
	checkPairing("after Player Loaded", false)

	t.Log("sending one returning within-chunk MovePos to x=13.25")
	move(victim, 13.25, 201, -8.5)
	requirePose(victim, crossDeathNether, "Pos:[13.25d,201d,-8.5d]", "cross-death-nether-move-accepted")
	window("after accepted returning movement")
	checkPairing("after movement", true)
}
