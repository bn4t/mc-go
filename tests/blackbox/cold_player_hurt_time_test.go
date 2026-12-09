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

func TestColdPlayerHurtTimeNativeSaveParity(t *testing.T) {
	const positive, negative, fresh = "HurtPositive", "HurtNegative", "HurtFresh"
	jar := blackboxJar(t)
	seed := filepath.Join(t.TempDir(), "world")
	for _, fixture := range []struct {
		name string
		time int16
	}{{positive, 1200}, {negative, -7}, {fresh, 0}} {
		writeColdNativePlayer(t, seed, fixture.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(fixture.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, 170.5, 0.5}},
			"Health":         float32(20),
			"HurtTime":       fixture.time,
			"playerGameType": int32(server.GameModeSurvival),
		})
	}
	for path, body := range map[string]string{
		"pack.mcmeta":                           `{"pack":{"description":"player hurt time","min_format":107,"max_format":107}}`,
		"data/hurttime/function/hit.mcfunction": "execute store success score HitApplied HurtProbe run damage @s 1 minecraft:generic\nexecute store result score FreshHit HurtProbe run data get entity @s HurtTime\n",
	} {
		path := filepath.Join(seed, "datapacks", "hurttime", path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	startOfficial := func(t *testing.T, dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, console, wait := vanillaConsole(t, jar, port,
			map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
			map[string]string{"ops.json": opsJSONFor(positive, negative, fresh)}, dir)
		console("tick freeze")
		return addr, func() {
			console("stop")
			if code := wait(); code != 0 {
				t.Fatalf("vanilla exited %d:\n%s", code, vanillaLogTailText(dir))
			}
		}
	}
	run := func(t *testing.T, addr, worldDir string, createObjectives bool) {
		t.Helper()
		for _, actor := range []string{positive, negative} {
			t.Run(actor, func(t *testing.T) {
				saved := func() int32 {
					t.Helper()
					value := readPlayerSaveNBT(t, worldDir, actor)["HurtTime"]
					ticks, ok := value.(int16)
					if !ok {
						t.Fatalf("saved HurtTime = %T(%v), want signed short", value, value)
					}
					return int32(ticks)
				}
				seed := saved()
				ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
				defer cancel()
				client := compactSaveOpen(t, ctx, addr, 776, actor)
				defer client.Close()
				driver := movingBorderDriver{t: t, ctx: ctx, client: client}
				if createObjectives && actor == positive {
					movingBorderReply(t, driver.command("scoreboard objectives add HurtProbe dummy"), "commands.scoreboard.objectives.add.success")
					movingBorderReply(t, driver.command("scoreboard objectives add HurtClock minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
				}
				read := func() int32 {
					movingBorderReply(t, driver.command("execute store result score @s HurtProbe run data get entity @s HurtTime"), "commands.data.entity.query")
					return readEndReturnInteger(t, &driver, "scoreboard players get @s HurtProbe", "commands.scoreboard.players.get.success")
				}
				first := read()
				waitHurtTimePlayerFrames(t, &driver)
				second := read()
				movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
				after := saved()
				t.Logf("HurtTime signed short %d, live values %d and %d, flushed %d", seed, first, second, after)
				if actor == positive && !(after > 0 && after <= second && second < first && first <= seed) {
					t.Fatal("positive HurtTime did not decrease through admitted player frames and the native save")
				}
				if actor == negative && (seed != -7 || first != seed || second != seed || after != seed) {
					t.Fatal("negative HurtTime changed")
				}
			})
		}
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, 776, fresh)
		defer client.Close()
		driver := movingBorderDriver{t: t, ctx: ctx, client: client}
		waitHurtTimePlayerFrames(t, &driver)
		movingBorderReply(t, driver.command("scoreboard players set FreshHit HurtProbe -1"), "commands.scoreboard.players.set.success.single")
		movingBorderReply(t, driver.command("scoreboard players set HitApplied HurtProbe -1"), "commands.scoreboard.players.set.success.single")
		driver.command("function hurttime:hit")
		if got := readEndReturnInteger(t, &driver, "scoreboard players get HitApplied HurtProbe", "commands.scoreboard.players.get.success"); got != 1 {
			t.Fatalf("fresh damage command success = %d, want 1", got)
		}
		if got := readEndReturnInteger(t, &driver, "scoreboard players get FreshHit HurtProbe", "commands.scoreboard.players.get.success"); got != 10 {
			t.Fatalf("same-frame HurtTime from a fresh hit = %d, want 10", got)
		}
	}
	t.Run("vanilla", func(t *testing.T) {
		dir := t.TempDir()
		worldDir := filepath.Join(dir, "world")
		cpWorld(t, seed, worldDir)
		addr, stop := startOfficial(t, dir)
		defer stop()
		run(t, addr, worldDir, true)
	})
	goWorld := filepath.Join(t.TempDir(), "world")
	if !t.Run("mc-go", func(t *testing.T) {
		cpWorld(t, seed, goWorld)
		s, addr, stop := nativeSavePublicServer(t, goWorld)
		defer stop()
		for _, actor := range []string{positive, negative, fresh} {
			s.SetOpLevel(actor, 4)
		}
		s.RunConsoleCommand("tick freeze")
		run(t, addr, goWorld, true)
	}) {
		return
	}
	t.Run("vanilla-readback", func(t *testing.T) {
		dir := t.TempDir()
		worldDir := filepath.Join(dir, "world")
		copyVerifiedNormalColdWorld(t, goWorld, worldDir, "mc-go player HurtTime to vanilla")
		addr, stop := startOfficial(t, dir)
		defer stop()
		run(t, addr, worldDir, false)
	})
}

func waitHurtTimePlayerFrames(t *testing.T, driver *movingBorderDriver) {
	t.Helper()
	const marker = "hurt-clock-ready"
	deadline := time.Now().Add(10 * time.Second)
	for {
		packets := driver.command(`execute if score @s HurtClock matches 0.. run tellraw @s "hurt-clock-ready"`)
		if slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, marker) }) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing admitted player clock")
		}
	}
	frame := func() int32 {
		return readEndReturnInteger(t, driver, "scoreboard players get @s HurtClock", "commands.scoreboard.players.get.success")
	}
	target := frame() + 6
	for frame() < target {
		if time.Now().After(deadline) {
			t.Fatal("admitted player clock did not advance")
		}
	}
}
