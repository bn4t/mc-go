//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const personalScoreActor = "PersonalScore"

func TestPlayerPersonalScoreParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	props := map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(personalScoreActor)}
	startNative := func(dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, say, wait := vanillaConsole(t, jar, port, props, ops, dir)
		return addr, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("native server exited %d: %s", code, vanillaLogTailText(dir))
			}
		}
	}

	sourceDir := t.TempDir()
	sourceWorld := filepath.Join(sourceDir, "world")
	sourceAddr, stopSource := startNative(sourceDir)
	source := newPersonalScoreProbe(t, ctx, sourceAddr, "native source")
	source.exercise("score_seed", 0, 23)
	source.command("save-all flush", "commands.save.success")
	source.client.Close()
	stopSource()
	checkPersonalScoreState(t, "native player file", readPlayerSaveNBT(t, sourceWorld, personalScoreActor), 23, 23, 2)

	goWorld := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, sourceWorld, goWorld, "completed native save to Go")
	runtime, goAddr, stopGo := nativeSavePublicServer(t, goWorld)
	local := newPersonalScoreProbe(t, ctx, goAddr, "Go cold")
	local.live("cold read", 23, 23, 2)
	local.exercise("score_local", 23, 31)
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	completed := readPlayerSaveNBT(t, goWorld, personalScoreActor)
	checkPersonalScoreState(t, "completed Go player file", completed, 31, 31, 3)
	returnDir := t.TempDir()
	copyVerifiedNormalColdWorld(t, goWorld, filepath.Join(returnDir, "world"), "completed Go save to native")
	local.client.Close()
	stopGo()

	returnAddr, stopReturn := startNative(returnDir)
	returned := newPersonalScoreProbe(t, ctx, returnAddr, "native readback")
	returned.live("cold read of Go value", 31, 31, 3)
	returned.client.Close()
	stopReturn()
	checkPersonalScoreState(t, "native readback player file", readPlayerSaveNBT(t, filepath.Join(returnDir, "world"), personalScoreActor),
		31, 31, 3)
}

type personalScoreProbe struct {
	t      *testing.T
	ctx    context.Context
	client *conformance.PlayClient
	driver movingBorderDriver
	label  string
	tx     int32
}

func newPersonalScoreProbe(t *testing.T, ctx context.Context, addr, label string) *personalScoreProbe {
	t.Helper()
	client := compactSaveOpen(t, ctx, addr, 776, personalScoreActor)
	return &personalScoreProbe{t: t, ctx: ctx, client: client, label: label,
		driver: movingBorderDriver{t: t, ctx: ctx, client: client}}
}

func (p *personalScoreProbe) command(cmd, key string) {
	p.t.Helper()
	movingBorderReply(p.t, p.driver.command(cmd), key)
}

func (p *personalScoreProbe) tag(id int32) map[string]any {
	p.t.Helper()
	p.tx++
	return queryCakeParityTag(p.t, p.ctx, p.client, p.tx, id)
}

func (p *personalScoreProbe) live(phase string, score, total, level int32) {
	p.t.Helper()
	tag := p.tag(p.client.EntityID)
	uuid := coldAllayHeldUUIDWords(server.OfflineUUID(personalScoreActor))
	if !reflect.DeepEqual(tag["UUID"], uuid[:]) {
		p.t.Fatalf("%s %s unexpected owner UUID %#v", p.label, phase, tag["UUID"])
	}
	checkPersonalScoreState(p.t, p.label+" "+phase, tag, score, total, level)
}

func checkPersonalScoreState(t *testing.T, label string, tag map[string]any, score, total, level int32) {
	t.Helper()
	bar, barOK := tag["XpP"].(float32)
	gotLevel, levelOK := tag["XpLevel"].(int32)
	if !barOK || !levelOK || (level >= 0 && gotLevel != level) || tag["XpTotal"] != total || !(bar >= 0 && bar < 1) {
		t.Fatalf("%s XP = %#v/%#v/%#v, want total=%d level=%d and a typed bar", label, tag["XpTotal"], tag["XpLevel"], tag["XpP"], total, level)
	}
	actual := tag["Score"]
	if actual != score {
		t.Fatalf("%s personal Score=%#v (%T), want signed int %d", label, actual, actual, score)
	}
	t.Logf("%s personal Score=%#v (%T), reference=%d, XpTotal=%d XpLevel=%d XpP=%g", label, actual, actual, score, total, gotLevel, bar)
}

func (p *personalScoreProbe) exercise(objective string, base, finalAward int32) {
	p.t.Helper()
	const noLevelCheck = -1
	arena := [3]float64{8.5, 162, 8.5}
	if base == 0 {
		p.command("fill 2 161 2 13 161 13 minecraft:stone", "commands.fill.success")
	}
	noteUseCondition(p.t, &p.driver, "if block 8 161 8 minecraft:stone if block 3 161 3 minecraft:stone")
	placeNoteUsePlayer(p.t, p.ctx, p.client, arena)
	p.command("spawnpoint @s 3 162 3", "commands.spawnpoint.success.single")
	p.command("tick freeze", "commands.tick.status.frozen")
	const noOrbs = "unless entity @e[type=minecraft:experience_orb,x=8.5,y=162,z=8.5,distance=..3]"
	noteUseCondition(p.t, &p.driver, noOrbs)

	p.command("scoreboard objectives add "+objective+" dummy", "commands.scoreboard.objectives.add.success")
	p.command("scoreboard players set @s "+objective+" 414", "commands.scoreboard.players.set.success.single")
	checkObjective := func() { noteUseCondition(p.t, &p.driver, "if score @s "+objective+" matches 414") }
	checkObjective()
	p.live("after independent objective", base, base, noLevelCheck)
	p.command("experience add @s 19 points", "commands.experience.add.points.success.single")
	p.live("after signed award +19", base+19, base+19, noLevelCheck)
	p.command("experience add @s -4 points", "commands.experience.add.points.success.single")
	p.live("after signed award -4", base+15, base+15, noLevelCheck)
	p.command("experience set @s 3 levels", "commands.experience.set.levels.success.single")
	p.command("experience set @s 2 points", "commands.experience.set.points.success.single")
	p.live("after bare XP setters", base+15, base+15, 3)
	p.collectOrb()
	p.live("after exact orb pickup", base+18, base+18, 3)
	checkObjective()

	p.respawn(true, base+18, 3)
	p.live("after keep-inventory respawn", base+18, base+18, 3)
	checkObjective()
	placeNoteUsePlayer(p.t, p.ctx, p.client, arena)
	p.respawn(false, 0, 0)
	p.live("after normal respawn", 0, 0, 0)
	checkObjective()
	p.driver.command("kill @e[type=minecraft:experience_orb,x=8.5,y=162,z=8.5,distance=..3]")
	noteUseCondition(p.t, &p.driver, noOrbs)
	p.command(fmt.Sprintf("experience add @s %d points", finalAward), "commands.experience.add.points.success.single")
	p.live("before save", finalAward, finalAward, noLevelCheck)
}

func (p *personalScoreProbe) collectOrb() {
	p.t.Helper()
	orbType, ok := server.EntityTypeID("experience_orb")
	if !ok {
		p.t.Fatal("missing XP orb type")
	}
	const summon = `summon minecraft:experience_orb 9.5 162.6 8.5 {UUID:[I;13,6,0,2201],Count:1,Value:3s,NoGravity:1b,Motion:[0d,0d,0d],Age:0s}`
	uuid := [4]int32{13, 6, 0, 2201}
	var source dfSpawn
	var taken, removed int
	observe := func(packet conformance.Packet) {
		r := protocol.NewPacketReader(packet.Data)
		switch packet.ID {
		case server.IDPlaySpawnEntity:
			spawn, ok := dfDecodeSpawn(packet.Data)
			if ok && coldAllayHeldUUIDWords(spawn.uuid) == uuid {
				if spawn.typ != orbType || [3]float64{spawn.x, spawn.y, spawn.z} != ([3]float64{9.5, 162.6, 8.5}) || source.eid != 0 {
					p.t.Fatalf("unexpected XP orb pairing %+v", spawn)
				}
				source = spawn
			}
		case server.IDPlayTakeItem:
			id, a := r.VarInt()
			collector, b := r.VarInt()
			count, c := r.VarInt()
			if source.eid != 0 && id == source.eid {
				if a != nil || b != nil || c != nil || r.Remaining() != 0 || collector != p.client.EntityID || count != 1 {
					p.t.Fatalf("invalid XP orb pickup id=%d collector=%d count=%d body=%x", id, collector, count, packet.Data)
				}
				taken++
			}
		case server.IDPlayRemoveEntity:
			count, err := r.VarInt()
			if err != nil || count < 0 || int(count) > r.Remaining() {
				p.t.Fatalf("invalid removal packet %x", packet.Data)
			}
			for range count {
				id, err := r.VarInt()
				if err != nil {
					p.t.Fatal(err)
				}
				if source.eid != 0 && id == source.eid {
					removed++
				}
			}
		}
	}
	p.command("gamemode spectator @s", "commands.gamemode.success.self")
	frozen := readNotePlaybackAge(p.t, p.ctx, p.client, observe)
	notePowerCommand(p.t, p.ctx, p.client, summon, "commands.summon.success", "score-orb-spawn", observe)
	if source.eid == 0 {
		waitNoteUsePacket(p.t, p.ctx, p.client, "paired score orb", func(packet conformance.Packet) bool {
			observe(packet)
			return source.eid != 0
		})
	}
	tag := p.tag(source.eid)
	if !reflect.DeepEqual(tag["UUID"], uuid[:]) || tag["Age"] != int16(0) || tag["Count"] != int32(1) || tag["Value"] != int16(3) {
		p.t.Fatalf("unqualified frozen source orb: %#v", tag)
	}
	notePowerCommand(p.t, p.ctx, p.client, "gamemode survival @s", "commands.gamemode.success.self", "score-orb-contact", observe)
	if taken == 0 || removed == 0 {
		waitNoteUsePacket(p.t, p.ctx, p.client, "actual score orb pickup and removal", func(packet conformance.Packet) bool {
			observe(packet)
			return taken != 0 && removed != 0
		})
	}
	if age := readNotePlaybackAge(p.t, p.ctx, p.client, observe); age != frozen || taken != 1 || removed != 1 {
		p.t.Fatalf("XP orb id=%d pickups=%d removals=%d game time=%d→%d", source.eid, taken, removed, frozen, age)
	}
	p.t.Logf("%s orb id=%d collected by actor id=%d at game time %d", p.label, source.eid, p.client.EntityID, frozen)
}

func (p *personalScoreProbe) respawn(keep bool, total, level int32) {
	p.t.Helper()
	p.command(fmt.Sprintf("gamerule minecraft:keep_inventory %t", keep), "commands.gamerule.set")
	if err := p.client.Command("kill @s"); err != nil {
		p.t.Fatal(err)
	}
	death := waitNoteUsePacket(p.t, p.ctx, p.client, "combat death", func(packet conformance.Packet) bool {
		return packet.ID == server.IDPlayCombatDeath
	})
	if id, err := protocol.NewPacketReader(death.Data).VarInt(); err != nil || id != p.client.EntityID {
		p.t.Fatalf("Combat Death id=%d body=%x", id, death.Data)
	}
	mixedSend(p.t, p.client, server.IDPlayClientStatusSB, []byte{0})
	var respawn, arrival, xp, healthy bool
	observe := func(packet conformance.Packet) {
		switch packet.ID {
		case server.IDPlayRespawn:
			respawn = true
		case server.IDPlaySyncPos:
			x, y, z, ok := parseSyncPos(packet.Data)
			arrival = respawn && ok && ([3]float64{x, y, z} == [3]float64{3.5, 162.1, 3.5})
		case server.IDPlaySetExperience:
			if respawn {
				state := decodeDeathXPSync(p.t, packet)
				if state.level != level || state.total != total {
					p.t.Fatalf("keep_inventory=%t respawn XP %+v, want total=%d level=%d", keep, state, total, level)
				}
				xp = true
			}
		case server.IDPlaySetHealth:
			health, err := protocol.NewPacketReader(packet.Data).Float()
			healthy = healthy || respawn && err == nil && health == 20
		}
	}
	waitNoteUsePacket(p.t, p.ctx, p.client, "replacement body and spawn teleport", func(packet conformance.Packet) bool {
		observe(packet)
		return arrival
	})
	mixedSend(p.t, p.client, server.IDPlayPlayerLoadedSB, nil)
	if !xp || !healthy {
		waitNoteUsePacket(p.t, p.ctx, p.client, "replacement XP and health", func(packet conformance.Packet) bool {
			observe(packet)
			return xp && healthy
		})
	}
}
