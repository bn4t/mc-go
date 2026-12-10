//go:build blackbox

package blackbox

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdAwakeSleepTimerNativeSaveParity(t *testing.T) {
	const negative, positive = "SleepSavedNeg", "SleepSavedPos"
	jar := blackboxJar(t)
	seed := filepath.Join(t.TempDir(), "world")
	for actor, timer := range map[string]int16{negative: -7, positive: 4} {
		writeColdNativePlayer(t, seed, actor, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(actor)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, 170.5, 0.5}},
			"Health":         float32(20),
			"SleepTimer":     timer,
			"playerGameType": int32(server.GameModeSurvival),
		})
	}

	startOfficial := func(t *testing.T, dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, console, wait := vanillaConsole(t, jar, port,
			map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
			map[string]string{"ops.json": opsJSONFor(negative, positive)}, dir)
		console("tick rate 5")
		console("tick freeze")
		return addr, func() {
			console("stop")
			if code := wait(); code != 0 {
				t.Fatalf("vanilla exited %d:\n%s", code, vanillaLogTailText(dir))
			}
		}
	}
	run := func(t *testing.T, addr, dir, export string) {
		t.Helper()
		for _, actor := range []string{negative, positive} {
			t.Run(actor, func(t *testing.T) {
				saved := func() int32 {
					t.Helper()
					tag := readPlayerSaveNBT(t, dir, actor)
					if _, sleeping := tag["sleeping_pos"]; sleeping {
						t.Fatal("awake save unexpectedly contains sleeping_pos")
					}
					timer, ok := tag["SleepTimer"].(int16)
					if !ok {
						t.Fatalf("saved SleepTimer = %T(%v), want a signed short", tag["SleepTimer"], tag["SleepTimer"])
					}
					return int32(timer)
				}
				seed := saved()
				ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
				defer cancel()
				peer := compactSaveOpen(t, ctx, addr, 776, actor)
				defer peer.Close()
				d := movingBorderDriver{t: t, ctx: ctx, client: peer}
				if actor == negative {
					movingBorderReply(t, d.command("scoreboard objectives add SleepProbe dummy"), "commands.scoreboard.objectives.add.success")
					movingBorderReply(t, d.command("scoreboard objectives add SleepClock minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
				}
				const ready = "sleep-clock-ready"
				for {
					packets := d.command(`execute if score @s SleepClock matches 0.. run tellraw @s "sleep-clock-ready"`)
					if slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, ready) }) {
						break
					}
					if ctx.Err() != nil {
						t.Fatal("missing awake player clock")
					}
				}
				read := func() int32 {
					movingBorderReply(t, d.command("execute store result score @s SleepProbe run data get entity @s SleepTimer"), "commands.data.entity.query")
					return readEndReturnInteger(t, &d, "scoreboard players get @s SleepProbe", "commands.scoreboard.players.get.success")
				}
				frame := func() int32 {
					return readEndReturnInteger(t, &d, "scoreboard players get @s SleepClock", "commands.scoreboard.players.get.success")
				}
				age, before := d.age(), read()
				until := frame() + 6
				for frame() < until {
					if ctx.Err() != nil {
						t.Fatal("awake player clock did not advance")
					}
				}
				after := read()
				if current := d.age(); current != age {
					t.Fatalf("world age changed under freeze from %d to %d", age, current)
				}
				movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
				flushed := saved()
				t.Logf("SleepTimer seed %d, live %d then %d, saved %d", seed, before, after, flushed)
				switch actor {
				case negative:
					if seed != -7 || before != seed || after != seed || flushed != seed {
						t.Fatal("negative SleepTimer changed")
					}
				case positive:
					if !(seed > 0 && before >= seed && after > before && flushed >= after && flushed < 110) {
						t.Fatal("positive SleepTimer did not resume through frozen player ticks and save before expiration")
					}
				}
				if export != "" {
					relative := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(actor))+".dat")
					file, err := os.ReadFile(filepath.Join(dir, relative))
					if err != nil {
						t.Fatal(err)
					}
					if err := os.MkdirAll(filepath.Join(export, filepath.Dir(relative)), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(export, relative), file, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if actor == positive {
					d.command("tick sprint 140")
					for d.age() < age+140 {
						if ctx.Err() != nil {
							t.Fatal("sleep timer sprint did not complete")
						}
					}
					if got := read(); got != 0 {
						t.Fatalf("SleepTimer after sprint = %d, want zero", got)
					}
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					if got := saved(); got != 0 {
						t.Fatalf("expired SleepTimer saved as %d, want zero", got)
					}
				}
			})
		}
	}

	t.Run("vanilla", func(t *testing.T) {
		dir := t.TempDir()
		worldDir := filepath.Join(dir, "world")
		cpWorld(t, seed, worldDir)
		addr, stop := startOfficial(t, dir)
		defer stop()
		run(t, addr, worldDir, "")
	})
	readbackDir := t.TempDir()
	readback := filepath.Join(readbackDir, "world")
	if !t.Run("mc-go", func(t *testing.T) {
		worldDir := filepath.Join(t.TempDir(), "world")
		cpWorld(t, seed, worldDir)
		s, addr, stop := nativeSavePublicServer(t, worldDir)
		defer stop()
		s.SetOpLevel(negative, 4)
		s.SetOpLevel(positive, 4)
		s.RunConsoleCommand("tick rate 5")
		s.RunConsoleCommand("tick freeze")
		run(t, addr, worldDir, readback)
	}) {
		return
	}
	t.Run("vanilla-readback", func(t *testing.T) {
		addr, stop := startOfficial(t, readbackDir)
		defer stop()
		run(t, addr, readback, "")
	})
}
