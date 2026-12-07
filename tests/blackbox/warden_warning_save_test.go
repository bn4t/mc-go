//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

type savedWardenWarning struct {
	age, level, cooldown int32
}

func TestWardenWarningNativeSaveParity(t *testing.T) {
	seeds := []struct {
		name  string
		input *savedWardenWarning
		want  func(int32) savedWardenWarning
	}{
		{"WarningKeep", &savedWardenWarning{10, 3, 2000}, func(frames int32) savedWardenWarning {
			return savedWardenWarning{10 + frames, 3, 2000 - frames}
		}},
		{"WarningDecay", &savedWardenWarning{11998, 3, 2000}, func(frames int32) savedWardenWarning {
			return savedWardenWarning{frames - 3, 2, 2000 - frames}
		}},
		{"WarningIdle", nil, func(frames int32) savedWardenWarning {
			return savedWardenWarning{age: frames}
		}},
	}
	worldDir := filepath.Join(t.TempDir(), "world")
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")
	var readbackFrames int32
	files := map[string]string{"ops.json": opsJSONFor("WarningKeep", "WarningDecay", "WarningIdle")}
	for _, seed := range seeds {
		uuid := server.OfflineUUID(seed.name)
		path := filepath.Join("world", "players", "data", server.DashUUID(uuid)+".dat")
		files[path] = string(encodeWardenWarningPlayer(t, uuid, seed.input))
	}
	props := map[string]string{"view-distance": "2", "simulation-distance": "2", "spawn-monsters": "false"}
	targets := requireBlackboxFiles(t, props, files, func(s *server.Server) {
		s.WorldDir = worldDir
		for path, data := range files {
			if path == "ops.json" {
				continue
			}
			file := filepath.Join(filepath.Dir(worldDir), path)
			if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		for _, seed := range seeds {
			s.SetOpLevel(seed.name, 4)
		}
	})
	defer targets.cleanup()

	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, worldDir},
	} {
		t.Run(target.name, func(t *testing.T) {
			for _, seed := range seeds {
				t.Run(seed.name, func(t *testing.T) {
					peer := openChatTestPeer(t, target.addr, seed.name)
					d := movingBorderDriver{t: t, ctx: t.Context(), client: peer}
					if seed.name == "WarningKeep" {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
					}
					age := d.age()
					waitEffectiveSpawnFrames(t, &d, "first warning snapshot")
					var previousFrames int32
					for i := 0; i < 2; i++ {
						if i != 0 {
							waitEffectiveSpawnFrames(t, &d, "between warning snapshots")
						}
						previousFrames = checkWarningSave(&d, target.world, seed.name, previousFrames, seed.want)
					}
					d.expectAge(age)
					if target.name == "mc-go" && seed.name == "WarningKeep" && !t.Failed() {
						cpWorld(t, target.world, readbackWorld)
						readbackFrames = previousFrames
					}
				})
			}
		})
	}

	if t.Failed() {
		return
	}
	targets.cleanup()
	t.Run("mc-go-to-vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		seed := seeds[0]
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, map[string]string{"ops.json": opsJSONFor(seed.name)}, readbackDir)
		defer stop()
		peer := openChatTestPeer(t, addr, seed.name)
		d := movingBorderDriver{t: t, ctx: t.Context(), client: peer}
		movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
		age := d.age()
		// The scoreboard only witnesses new frames. The independent
		// stats file supplies the cumulative count imported from Go.
		d.command("scoreboard objectives remove " + effectiveSpawnFrameObjective)
		movingBorderReply(t, d.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		waitEffectiveSpawnFrames(t, &d, "official readback")
		checkWarningSave(&d, readbackWorld, seed.name, readbackFrames, seed.want)
		d.expectAge(age)
	})
}

func checkWarningSave(d *movingBorderDriver, world, name string, previous int32, expected func(int32) savedWardenWarning) int32 {
	t := d.t
	t.Helper()
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	root := readPlayerSaveNBT(t, world, name)
	frames := savedWarningPlayTime(t, world, name)
	if frames < 3 || frames <= previous || frames >= 2000 {
		t.Fatalf("saved Play Time %d after %d, want a new frame in [3,2000)", frames, previous)
	}
	want := expected(frames).fields()
	if got := root["warden_spawn_tracker"]; !reflect.DeepEqual(got, want) {
		t.Errorf("at Play Time %d: warden_spawn_tracker=%#v, want %#v", frames, got, want)
	}
	return frames
}

func encodeWardenWarningPlayer(t *testing.T, uuid [16]byte, tracker *savedWardenWarning) []byte {
	t.Helper()
	root := map[string]any{
		"DataVersion":    int32(4903),
		"Dimension":      "minecraft:overworld",
		"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, -60.0, 0.5}},
		"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{float32(0), float32(0)}},
		"Health":         float32(20),
		"playerGameType": int32(0),
		"UUID": []int32{
			int32(binary.BigEndian.Uint32(uuid[0:4])), int32(binary.BigEndian.Uint32(uuid[4:8])),
			int32(binary.BigEndian.Uint32(uuid[8:12])), int32(binary.BigEndian.Uint32(uuid[12:16])),
		},
	}
	if tracker != nil {
		root["warden_spawn_tracker"] = tracker.fields()
	}
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	if err := nbt.WriteNamed(compressed, "", root); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func savedWarningPlayTime(t *testing.T, world, name string) int32 {
	t.Helper()
	path := filepath.Join(world, "players", "stats", server.DashUUID(server.OfflineUUID(name))+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stats struct {
		Stats map[string]map[string]int32 `json:"stats"`
	}
	if err := json.Unmarshal(raw, &stats); err != nil {
		t.Fatal(err)
	}
	ticks, ok := stats.Stats["minecraft:custom"]["minecraft:play_time"]
	if !ok || ticks <= 0 {
		t.Fatalf("missing positive Play Time in %s", path)
	}
	return ticks
}

func (w savedWardenWarning) fields() map[string]any {
	return map[string]any{
		"ticks_since_last_warning": w.age,
		"warning_level":            w.level,
		"cooldown_ticks":           w.cooldown,
	}
}
