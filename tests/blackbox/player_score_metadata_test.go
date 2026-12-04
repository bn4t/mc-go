//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	scoreMetadataActor  = "ScoreWireActor"
	scoreMetadataWatch  = "ScoreWireWatch"
	scoreMetadataLate   = "ScoreWireLate"
	scoreMetadataIndex  = 18
	scoreMetadataType   = 1
	scoreMetadataMarker = "score-meta-death-award"
)

func TestPlayerScoreMetadataParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	props := map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"}
	ops := opsJSONFor(scoreMetadataActor, scoreMetadataWatch, scoreMetadataLate)
	start := func(t *testing.T, dir string, files map[string]string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, say, wait := vanillaConsole(t, jar, port, props, files, dir)
		return addr, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("native server exited %d: %s", code, vanillaLogTailText(dir))
			}
		}
	}
	sourceDir := t.TempDir()
	sourceWorld := filepath.Join(sourceDir, "world")
	sourceAddr, stopSource := start(t, sourceDir, map[string]string{
		"ops.json":                              ops,
		"world/datapacks/scoremeta/pack.mcmeta": `{"pack":{"description":"Score metadata ordering","min_format":107,"max_format":107}}`,
		"world/datapacks/scoremeta/data/scoremeta/function/award_death.mcfunction": "experience add @s 4 points\n" +
			"execute if data entity @s {XpTotal:28} run tellraw @s \"" + scoreMetadataMarker + "\"\nkill @s\n",
	})
	seed := compactSaveOpen(t, ctx, sourceAddr, 776, scoreMetadataActor)
	seedDriver := movingBorderDriver{t: t, ctx: ctx, client: seed}
	movingBorderReply(t, seedDriver.command("fill 6 161 6 12 161 10 minecraft:stone"), "commands.fill.success")
	placeNoteUsePlayer(t, ctx, seed, [3]float64{8.5, 162, 8.5})
	movingBorderReply(t, seedDriver.command("tick freeze"), "commands.tick.status.frozen")
	setupScoreMetadataClock(&seedDriver, "ScoreMetaSeed")
	seedTrace := scoreMetadataTrace{t: t, target: seed.EntityID, owner: true, clock: "ScoreMetaSeed", clientName: scoreMetadataActor}
	seedTrace.frames(ctx, seed)
	seedTrace.events = nil
	notePowerCommand(t, ctx, seed, "experience add @s 19 points", "commands.experience.add.points.success.single", "score-meta-seed", seedTrace.observe)
	seedTrace.frames(ctx, seed)
	seedLive := queryCakeParityTag(t, ctx, seed, 8001, seed.EntityID)
	if seedLive["Score"] != int32(19) || seedLive["XpTotal"] != int32(19) {
		t.Fatalf("native seed Score=%#v XP=%#v, want typed 19", seedLive["Score"], seedLive["XpTotal"])
	}
	seedTrace.checkScoreBeforeXP("fresh award", 19, 19)
	t.Logf("native fresh award owner stream=%v", seedTrace.events)
	movingBorderReply(t, seedDriver.command("save-all flush"), "commands.save.success")
	seed.Close()
	stopSource()
	if saved := readPlayerSaveNBT(t, sourceWorld, scoreMetadataActor); saved["Score"] != int32(19) || saved["XpTotal"] != int32(19) {
		t.Fatalf("native seed file Score=%#v XP=%#v", saved["Score"], saved["XpTotal"])
	}

	t.Run("native_cold", func(t *testing.T) {
		dir := t.TempDir()
		copyVerifiedNormalColdWorld(t, sourceWorld, filepath.Join(dir, "world"), "native positive replay")
		addr, stop := start(t, dir, map[string]string{"ops.json": ops})
		defer stop()
		runScoreMetadataCold(t, ctx, addr, "ScoreMetaCold", true)
	})
	t.Run("mcgo_cold", func(t *testing.T) {
		world := filepath.Join(t.TempDir(), "world")
		copyVerifiedNormalColdWorld(t, sourceWorld, world, "native score seed to Go")
		_, addr, stop := nativeSavePublicServer(t, world)
		defer stop()
		runScoreMetadataCold(t, ctx, addr, "ScoreMetaLocal", false)
	})
}

func setupScoreMetadataClock(d *movingBorderDriver, objective string) {
	d.t.Helper()
	movingBorderReply(d.t, d.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(d.t, d.command("scoreboard objectives setdisplay sidebar "+objective), "commands.scoreboard.objectives.display.set")
}

func runScoreMetadataCold(t *testing.T, ctx context.Context, addr, clock string, native bool) {
	t.Helper()
	watcher := compactSaveOpen(t, ctx, addr, 776, scoreMetadataWatch)
	defer watcher.Close()
	watchDriver := movingBorderDriver{t: t, ctx: ctx, client: watcher}
	placeNoteUsePlayer(t, ctx, watcher, [3]float64{10.5, 162, 8.5})
	movingBorderReply(t, watchDriver.command("tick freeze"), "commands.tick.status.frozen")
	setupScoreMetadataClock(&watchDriver, clock)
	frozen := watchDriver.age()

	client := compactSaveOpen(t, ctx, addr, 776, scoreMetadataActor)
	defer client.Close()
	owner := scoreMetadataTrace{t: t, target: client.EntityID, owner: true, clientName: scoreMetadataActor, clock: clock}
	other := scoreMetadataTrace{t: t, target: client.EntityID, clientName: scoreMetadataWatch, clock: clock}
	for _, packet := range client.InitialPackets() {
		owner.observe(packet)
	}
	for _, packet := range watcher.InitialPackets() {
		other.observe(packet)
	}
	waitNoteUsePacket(t, ctx, watcher, "cold actor pairing bundle", func(packet conformance.Packet) bool {
		other.observe(packet)
		return other.paired
	})
	owner.frames(ctx, client)
	other.frames(ctx, watcher)
	cold := queryCakeParityTag(t, ctx, client, 8002, client.EntityID)
	if cold["XpTotal"] != int32(19) || cold["Score"] != int32(19) {
		t.Fatalf("cold Score=%#v XP=%#v owner=%v watcher=%v", cold["Score"], cold["XpTotal"], owner.events, other.events)
	}
	owner.checkScoreBeforeXP("cold owner", 19, 19)
	other.checkPairScore(19)
	t.Logf("cold Score=%#v XP=%#v owner=%v watcher=%v", cold["Score"], cold["XpTotal"], owner.events, other.events)

	owner.events, other.events = nil, nil
	notePowerCommand(t, ctx, client, "experience add @s 5 points", "commands.experience.add.points.success.single", "score-meta-award", owner.observe)
	owner.frames(ctx, client)
	other.frames(ctx, watcher)
	grown := queryCakeParityTag(t, ctx, client, 8003, client.EntityID)
	if grown["XpTotal"] != int32(24) || grown["Score"] != int32(24) || !slices.Equal(other.events, []string{"data:24"}) {
		t.Fatalf("award Score=%#v XP=%#v owner=%v watcher=%v", grown["Score"], grown["XpTotal"], owner.events, other.events)
	}
	owner.checkScoreBeforeXP("live award", 24, 24)
	t.Logf("live +5 Score=%#v XP=%#v owner=%v watcher=%v", grown["Score"], grown["XpTotal"], owner.events, other.events)

	checkLateScoreObserver(t, ctx, addr, client.EntityID)
	movingBorderReply(t, watchDriver.command("spawnpoint "+scoreMetadataActor+" 12 162 8"), "commands.spawnpoint.success.single")
	movingBorderReply(t, watchDriver.command("gamerule minecraft:keep_inventory true"), "commands.gamerule.set")
	owner.events, other.events = nil, nil
	if err := client.Command("function scoremeta:award_death"); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, ctx, client, "same-dispatch award and Combat Kill", func(packet conformance.Packet) bool {
		owner.observe(packet)
		return owner.death
	})
	if !slices.Contains(owner.events, "same-dispatch-xp:28") {
		t.Fatalf("missing live XP confirmation before Combat Kill: %v", owner.events)
	}
	other.frames(ctx, watcher)
	if got := readNotePlaybackAge(t, ctx, watcher, other.observe); got != frozen {
		t.Fatalf("world age changed from %d to %d", frozen, got)
	}
	var ping protocol.Buffer
	ping.Long(0x5C0E1801)
	mixedSend(t, client, server.IDPlayPingRequestSB, ping.Bytes())
	waitNoteUsePacket(t, ctx, client, "post-death Play pong", func(packet conformance.Packet) bool {
		owner.observe(packet)
		return packet.ID == server.IDPlayPongResponseCB && bytes.Equal(packet.Data, ping.Bytes())
	})
	t.Logf("same-dispatch award and death, actor Score at Combat Kill=%d, owner=%v watcher=%v", owner.deathScore, owner.events, other.events)
	if !native {
		owner.checkScoreBeforeXP("same-dispatch award", 28, 28)
		if owner.deathScore != 28 || slices.Index(owner.events, "xp:28") >= slices.Index(owner.events, "death:28") ||
			!slices.Equal(other.events, []string{"data:28"}) {
			t.Fatalf("same-dispatch changed Score was not available through Combat Kill: owner=%v watcher=%v", owner.events, other.events)
		}
	}
	checkScoreMetadataRespawn(t, ctx, client, &owner, 28, 8004, !native)
	if !native {
		// Move the dying body off the retained spawn point. Player touches
		// still collect orbs while world physics is frozen.
		placeNoteUsePlayer(t, ctx, client, [3]float64{8.5, 162, 8.5})
		before := queryCakeParityTag(t, ctx, client, 8006, client.EntityID)
		pos, posOK := before["Pos"].(nbt.List)
		spawn, spawnOK := before["respawn"].(map[string]any)
		coords, coordsOK := spawn["pos"].([]int32)
		if !posOK || pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{8.5, float64(162), 8.5}) ||
			!spawnOK || !coordsOK || !slices.Equal(coords, []int32{12, 162, 8}) ||
			spawn["dimension"] != "minecraft:overworld" || spawn["forced"] != int8(1) ||
			before["Score"] != int32(28) || before["XpLevel"] != int32(3) {
			t.Fatalf("death body Score=%#v XP level=%#v Pos=%#v forced spawn=%#v",
				before["Score"], before["XpLevel"], before["Pos"], before["respawn"])
		}
		if points := deathOrbPoints(t, ctx, watcher, "score-drop-before"); points != 0 {
			t.Fatalf("death fixture already held %d XP", points)
		}
		movingBorderReply(t, watchDriver.command("gamerule minecraft:keep_inventory false"), "commands.gamerule.set")
		owner.events, owner.death, owner.pickups = nil, false, nil
		if err := client.Command("kill @s"); err != nil {
			t.Fatal(err)
		}
		waitNoteUsePacket(t, ctx, client, "ordinary loss Combat Kill", func(packet conformance.Packet) bool {
			owner.observe(packet)
			return owner.death
		})
		if owner.deathScore != 28 {
			t.Fatalf("Score reset before death screen: %v", owner.events)
		}
		const deathSite = "@e[type=minecraft:experience_orb,x=8.5,y=162,z=8.5,distance=..0.25]"
		noteUseCondition(t, &watchDriver, "if entity "+deathSite)
		if points := deathOrbPoints(t, ctx, watcher, "score-drop-created"); points != 21 {
			t.Fatalf("death at the separate arena site dropped %d XP, want 21", points)
		}
		checkScoreMetadataRespawn(t, ctx, client, &owner, 0, 8005, true)
		noteUseCondition(t, &watchDriver, "if entity "+deathSite)
		points := deathOrbPoints(t, ctx, watcher, "score-drop-still-present")
		if points != 21 || len(owner.pickups) != 0 {
			t.Fatalf("respawn disturbed the death-site XP: points=%d owner collections=%v", points, owner.pickups)
		}
		watchDriver.expectAge(frozen)
		t.Logf("ordinary replacement at the forced spawn left all %d XP at the separate death site", points)
	}
}

func checkLateScoreObserver(t *testing.T, ctx context.Context, addr string, target int32) {
	t.Helper()
	viewer := compactSaveOpen(t, ctx, addr, 776, scoreMetadataLate)
	defer viewer.Close()
	trace := scoreMetadataTrace{t: t, target: target, clientName: scoreMetadataLate}
	for _, packet := range viewer.InitialPackets() {
		trace.observe(packet)
	}
	if err := viewer.Command("tp @s 11.5 162 8.5"); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, ctx, viewer, "late watcher arena teleport", func(packet conformance.Packet) bool {
		trace.observe(packet)
		if packet.ID != server.IDPlaySyncPos {
			return false
		}
		x, y, z, ok := parseSyncPos(packet.Data)
		return ok && ([3]float64{x, y, z} == [3]float64{11.5, 162, 8.5})
	})
	if err := viewer.Move(11.5, 162, 8.5, 0, 0, true); err != nil {
		t.Fatal(err)
	}
	if !trace.paired {
		waitNoteUsePacket(t, ctx, viewer, "late watcher actor pairing bundle", func(packet conformance.Packet) bool {
			trace.observe(packet)
			return trace.paired
		})
	}
	trace.checkPairScore(24)
	t.Logf("distinct late watcher stream=%v", trace.events)
}

func checkScoreMetadataRespawn(t *testing.T, ctx context.Context, client *conformance.PlayClient, owner *scoreMetadataTrace, score, tx int32, ordered bool) {
	t.Helper()
	owner.events = nil
	mixedSend(t, client, server.IDPlayClientStatusSB, []byte{0})
	gotRespawn := false
	waitNoteUsePacket(t, ctx, client, "replacement owner and absolute position", func(packet conformance.Packet) bool {
		owner.observe(packet)
		if packet.ID == server.IDPlayRespawn {
			gotRespawn = true
			owner.events = append(owner.events, "respawn")
		}
		if !gotRespawn || packet.ID != server.IDPlaySyncPos {
			return false
		}
		pose := decodeEndCreditsPose(t, packet.Data)
		if pose.flags != 0 || pose.pos != ([3]float64{12.5, 162.1, 8.5}) {
			t.Fatalf("expected absolute forced spawn (12.5,162.1,8.5), got %+v", pose)
		}
		return true
	})
	mixedSend(t, client, server.IDPlayPlayerLoadedSB, nil)
	owner.frames(ctx, client)
	t.Logf("replacement wire for expected Score=%d owner=%v collected entity IDs=%v", score, owner.events, owner.pickups)
	if ordered {
		owner.checkScoreBeforeXP("replacement body", score, score)
		if slices.Index(owner.events, "respawn") >= slices.Index(owner.events, fmt.Sprintf("data:%d", score)) {
			t.Fatalf("Score does not belong to the replacement body: %v", owner.events)
		}
	}
	state := queryCakeParityTag(t, ctx, client, tx, client.EntityID)
	if state["Score"] != score || state["XpTotal"] != score || state["Health"] != float32(20) {
		t.Fatalf("replacement Score=%#v XP=%#v health=%#v, want Score/XP=%d and full health. Owner packets=%v collections=%v",
			state["Score"], state["XpTotal"], state["Health"], score, owner.events, owner.pickups)
	}
}

type scoreMetadataTrace struct {
	t                  *testing.T
	target             int32
	owner              bool
	clientName, clock  string
	frame, score       int32
	open, pair, paired bool
	death              bool
	deathScore         int32
	events             []string
	pickups            []int32
}

func (p *scoreMetadataTrace) checkScoreBeforeXP(label string, score, xp int32) {
	p.t.Helper()
	change, experience := fmt.Sprintf("data:%d", score), fmt.Sprintf("xp:%d", xp)
	scoreAt, xpAt := slices.Index(p.events, change), slices.Index(p.events, experience)
	if scoreAt < 0 || xpAt < 0 || scoreAt >= xpAt || slices.Contains(p.events[scoreAt+1:], change) {
		p.t.Fatalf("%s: want one %s before %s in %v", label, change, experience, p.events)
	}
}

func (p *scoreMetadataTrace) checkPairScore(score int32) {
	p.t.Helper()
	pair, value := slices.Index(p.events, "pair"), slices.Index(p.events, fmt.Sprintf("pair-data:%d", score))
	if pair < 0 || value <= pair {
		p.t.Fatalf("watcher did not pair with Score=%d: %v", score, p.events)
	}
}

func (p *scoreMetadataTrace) observe(packet conformance.Packet) {
	p.t.Helper()
	r := protocol.NewPacketReader(packet.Data)
	switch packet.ID {
	case server.LatestVersion().IDs.PlayBundleDelimiter:
		if p.open && p.pair {
			p.paired = true
			p.pair = false
		}
		p.open = !p.open
	case server.IDPlaySpawnEntity:
		id, err := r.VarInt()
		if p.owner || err != nil || id != p.target {
			return
		}
		spawn, ok := dfDecodeSpawn(packet.Data)
		if !ok || spawn.typ != mustEType(p.t, "player") || spawn.uuid != server.OfflineUUID(scoreMetadataActor) ||
			[3]float64{spawn.x, spawn.y, spawn.z} != ([3]float64{8.5, 162, 8.5}) || !p.open {
			p.t.Fatalf("invalid cold actor pairing id=%d in bundle=%t: %+v", id, p.open, spawn)
		}
		p.pair = true
		p.events = append(p.events, "pair")
	case server.IDPlayEntityMetadata:
		id, err := r.VarInt()
		if err != nil || id != p.target {
			return
		}
		scanMobLifecycleMetadata(p.t, r, func(index byte, kind int32) bool {
			if index != scoreMetadataIndex && kind != 42 { // Avatar's main hand
				return false
			}
			value, err := r.VarInt()
			if err != nil {
				p.t.Fatal(err)
			}
			if index == scoreMetadataIndex {
				if kind != scoreMetadataType {
					p.t.Fatalf("Score accessor serializer=%d body=%x", kind, packet.Data)
				}
				label := "data"
				if p.pair {
					label = "pair-data"
				}
				p.score = value
				p.events = append(p.events, fmt.Sprintf("%s:%d", label, value))
			}
			return true
		})
	case server.IDPlayUpdateScore:
		holder, a := r.String()
		objective, b := r.String()
		frame, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			p.t.Fatalf("invalid player clock packet %x", packet.Data)
		}
		if holder == p.clientName && objective == p.clock {
			p.frame = frame
		}
	case server.IDPlaySetExperience:
		if p.owner {
			p.events = append(p.events, fmt.Sprintf("xp:%d", decodeDeathXPSync(p.t, packet).total))
		}
	case server.IDPlayCombatDeath:
		id, err := r.VarInt()
		if p.owner && err == nil && id == p.target {
			p.death = true
			p.deathScore = p.score
			p.events = append(p.events, fmt.Sprintf("death:%d", p.deathScore))
		}
	case server.IDPlayTakeItem:
		if p.owner {
			source, a := r.VarInt()
			collector, b := r.VarInt()
			count, c := r.VarInt()
			if a != nil || b != nil || c != nil || count < 1 || r.Remaining() != 0 {
				p.t.Fatalf("invalid collection packet %x", packet.Data)
			}
			if collector == p.target {
				p.pickups = append(p.pickups, source)
			}
		}
	case server.IDPlaySystemChatCB:
		if p.owner && compactSaveLiteralToken(packet, scoreMetadataMarker) {
			p.events = append(p.events, "same-dispatch-xp:28")
		}
	}
}

func (p *scoreMetadataTrace) frames(ctx context.Context, client *conformance.PlayClient) {
	p.t.Helper()
	waitFrame := func(want int32) {
		if p.frame < want {
			waitNoteUsePacket(p.t, ctx, client, fmt.Sprintf("admitted %s player frame >= %d", client.Username(), want), func(packet conformance.Packet) bool {
				p.observe(packet)
				return p.frame >= want
			})
		}
	}
	waitFrame(1)
	waitFrame(p.frame + 3)
}
