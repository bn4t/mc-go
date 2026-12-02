//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
	goWorld := t.TempDir()
	files := map[string]string{"ops.json": opsJSONFor(deathFrameVictim, deathFrameObserver)}
	snapshot := strings.Join([]string{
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
	}, "\n") + "\n"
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
		t.Run(leg.name, func(t *testing.T) { measurePlayerDeathFrames(t, leg.addr) })
	}
}

func measurePlayerDeathFrames(t *testing.T, addr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	victim := compactSaveOpen(t, ctx, addr, 776, deathFrameVictim)
	defer victim.Close()
	observer := compactSaveOpen(t, ctx, addr, 776, deathFrameObserver)
	defer observer.Close()
	actor := movingBorderDriver{t: t, ctx: ctx, client: victim}
	witness := movingBorderDriver{t: t, ctx: ctx, client: observer}
	movingBorderReply(t, witness.command("tick freeze"), "commands.tick.status.frozen")
	movingBorderReply(t, witness.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
	movingBorderReply(t, witness.command("gamerule minecraft:immediate_respawn false"), "commands.gamerule.set")
	movingBorderReply(t, witness.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, witness.command("scoreboard objectives add DeathFrame dummy"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, witness.command("scoreboard objectives add DeathCalls deathCount"), "commands.scoreboard.objectives.add.success")
	waitEffectiveSpawnFrames(t, &witness, "observer admitted under freeze")
	waitEffectiveSpawnFrames(t, &actor, "victim admitted before death")
	if err := victim.Command("tp @s 0.5 -60 0.5 22.5 -11.25"); err != nil {
		t.Fatal(err)
	}
	pos := [3]float64{0.5, -60, 0.5}
	checkAnchorSync(t, "death frame victim pose", waitFractionalPlayerPosition(t, victim, pos).Data, pos, 22.5, -11.25)

	sample := func() deathFrameSample {
		t.Helper()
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
		snapshotRan := false
		fence, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := compactSaveFence(fence, victim, "death-frame-sampled", func(p conformance.Packet) {
			if p.ID == server.IDPlayRespawn || p.ID == server.IDPlayCombatDeath {
				t.Fatalf("unexpected packet %#x during death frame sampling", p.ID)
			}
			if compactSaveLiteralToken(p, "death-frame-atomic") {
				snapshotRan = true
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
		if !snapshotRan || len(values) != len(fields) || values[0] < -32768 || values[1] < 0 || values[3] < 0 {
			t.Fatalf("incomplete atomic sample, receipt %t scores %v", snapshotRan, values)
		}
		if values[6] != 0 || values[7] <= 0 {
			t.Fatalf("living observer has DeathTime %d and scaled Health %d", values[6], values[7])
		}
		return deathFrameSample{
			age: values[0], health: values[1], victim: values[2], observer: values[3], world: values[4], deaths: values[5],
			observerAge: values[6], observerHealth: values[7],
		}
	}
	living := sample()
	if living.age != 0 || living.health <= 0 || living.deaths != 0 || living.victim < 0 {
		t.Fatalf("victim lacks a fresh living body: %+v", living)
	}
	t.Logf("living frozen sample %+v", living)
	if err := victim.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	death := mixedWait(t, victim, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
	id, err := protocol.NewPacketReader(death.Data).VarInt()
	if err != nil || id != victim.EntityID {
		t.Fatalf("Combat Death entity %d, error %v, want %d", id, err, victim.EntityID)
	}
	t.Logf("Combat Death for victim %d, raw %x", id, death.Data)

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
	movingBorderReply(t, witness.command("tick unfreeze"), "commands.tick.status.running")
	window("unfrozen", false)
}
