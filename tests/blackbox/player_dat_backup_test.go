//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerDatBackupSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	withEffectiveSpawnServers(t, func(t *testing.T, addr, worldDir string, _ func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		const actor = effectiveDriverName
		client := compactSaveOpen(t, ctx, addr, 776, actor)
		defer client.Close()
		uuid := server.DashUUID(server.OfflineUUID(actor))
		relativePath := filepath.Join("players", "data", uuid+".dat")
		path := filepath.Join(worldDir, relativePath)
		read := func(path string) []byte {
			t.Helper()
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}
		save := func(level int32) []byte {
			t.Helper()
			movingBorderReply(t, capturePlayCommand(t, client, fmt.Sprintf("experience set @s %d levels", level)), "commands.experience.set.levels.success.single")
			movingBorderReply(t, capturePlayCommand(t, client, "save-all flush"), "commands.save.success")
			if got := readPlayerSaveNBT(t, worldDir, actor)["XpLevel"]; got != level {
				t.Fatalf("saved XpLevel = %v, want %d", got, level)
			}
			return read(path)
		}
		first := save(4)
		if _, err := os.Stat(path + "_old"); !os.IsNotExist(err) {
			t.Fatalf("first player save backup stat = %v, want missing file", err)
		}
		current := save(11)
		if previous := read(path + "_old"); !bytes.Equal(previous, first) || bytes.Equal(previous, current) {
			t.Fatal("player backup differs from the previous completed save")
		}
		t.Logf("player backup retained all %d bytes of the level-4 save", len(first))

		// Preserve the exact cut before logout writes another player file.
		readbackDir := t.TempDir()
		readbackWorld := filepath.Join(readbackDir, "world")
		cpWorld(t, worldDir, readbackWorld)
		readbackPath := filepath.Join(readbackWorld, relativePath)
		damaged := []byte{0x1f, 0x8b, 0x08}
		if err := os.WriteFile(readbackPath, damaged, 0o600); err != nil {
			t.Fatal(err)
		}
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for vanilla readback")
		}
		reload, stop := startVanillaInDir(t, jar, port, map[string]string{
			"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2",
		}, map[string]string{"ops.json": opsJSONFor(actor)}, readbackDir)
		defer stop()
		recovered := compactSaveOpen(t, ctx, reload, 776, actor)
		defer recovered.Close()
		if got := queryCakeParityTag(t, ctx, recovered, 1, recovered.EntityID)["XpLevel"]; got != int32(4) {
			t.Errorf("recovered live XpLevel = %v, want 4", got)
		}
		if !bytes.Equal(read(readbackPath), damaged) || !bytes.Equal(read(readbackPath+"_old"), first) {
			t.Error("vanilla player admission changed the primary or backup")
		}
		archives, err := filepath.Glob(filepath.Join(filepath.Dir(readbackPath), uuid+"_corrupted_*.dat"))
		if err != nil || len(archives) == 0 {
			t.Fatalf("damaged player archives = %v, glob error = %v", archives, err)
		}
		for _, archive := range archives {
			if !bytes.Equal(read(archive), damaged) {
				t.Errorf("archive %s differs from the damaged player file", filepath.Base(archive))
			}
		}
		t.Logf("vanilla preserved %d byte-identical damaged player archives", len(archives))
	})
}

func TestPlayerDatBackupLoginParity(t *testing.T) {
	jar := blackboxJar(t)
	const actor = "PlayerBackup"
	uuid := server.OfflineUUID(actor)
	dash := server.DashUUID(uuid)
	damaged := []byte{0x1f, 0x8b, 0x08}
	encode := func(level int32, x float64) []byte {
		t.Helper()
		words := coldAllayHeldUUIDWords(uuid)
		var raw bytes.Buffer
		compressed := gzip.NewWriter(&raw)
		if err := nbt.WriteNamed(compressed, "", map[string]any{
			"DataVersion": int32(world.DataVersion26_2), "UUID": words[:],
			"Dimension": "minecraft:overworld", "Pos": nbt.List{Elem: nbt.TagDouble, Items: []any{x, -60.0, 9.5}},
			"Health": float32(20), "XpLevel": level, "XpSeed": int32(1), "playerGameType": int32(server.GameModeAdventure),
		}); err != nil {
			t.Fatal(err)
		}
		if err := compressed.Close(); err != nil {
			t.Fatal(err)
		}
		return raw.Bytes()
	}
	latest, previous := encode(11, -9.5), encode(4, 24.5)
	for _, scenario := range []struct {
		name            string
		primary, backup []byte
		wantLevel       int32
		wantX           float64
		wantArchive     bool
	}{
		{"healthy", latest, previous, 11, -9.5, false},
		{"truncated", damaged, previous, 4, 24.5, true},
		{"missing", nil, previous, 4, 24.5, false},
		{"both-damaged", damaged, damaged, 0, 0, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			for _, backend := range []string{"vanilla", "mc-go"} {
				t.Run(backend, func(t *testing.T) {
					dir := t.TempDir()
					worldDir := filepath.Join(dir, "world")
					if err := world.WriteLevel(world.LevelData{
						Dir: worldDir, LevelName: "world", GameType: server.GameModeAdventure, Seed: 1,
						Spawn: [3]int{0, -60, 0},
					}); err != nil {
						t.Fatal(err)
					}
					playerDir := filepath.Join(worldDir, "players", "data")
					write := func(path string, data []byte) {
						t.Helper()
						if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(path, data, 0o600); err != nil {
							t.Fatal(err)
						}
					}
					path := filepath.Join(playerDir, dash+".dat")
					if scenario.primary != nil {
						write(path, scenario.primary)
					}
					write(path+"_old", scenario.backup)
					other := server.DashUUID(server.OfflineUUID("UnrelatedSave"))
					otherPath := filepath.Join(playerDir, other+".dat")
					if scenario.name == "healthy" {
						write(otherPath, damaged)
					}
					statsPath := filepath.Join(worldDir, "players", "stats", dash+".json")
					write(statsPath, []byte(fmt.Sprintf(`{"stats":{"minecraft:custom":{"minecraft:jump":7}},"DataVersion":%d}`, world.DataVersion26_2)))

					var addr string
					if backend == "vanilla" {
						port, ok := freePort()
						if !ok {
							t.Skip("loopback binds blocked")
						}
						var stop func()
						addr, stop = startVanillaInDir(t, jar, port, map[string]string{
							"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2",
						}, map[string]string{"ops.json": opsJSONFor(actor)}, dir)
						defer stop()
					} else {
						s, address, stop := nativeSavePublicServer(t, worldDir)
						defer stop()
						if err := s.LoadWorld(); err != nil {
							t.Fatalf("world could not start: %v", err)
						}
						addr = address
					}
					assertArchives := func(id string, want bool) {
						t.Helper()
						archives, err := filepath.Glob(filepath.Join(playerDir, id+"_corrupted_*.dat"))
						if err != nil || (len(archives) > 0) != want {
							t.Fatalf("archives for %s = %v (error %v), want present = %t", id, archives, err, want)
						}
						for _, archive := range archives {
							if data, err := os.ReadFile(archive); err != nil || !bytes.Equal(data, damaged) {
								t.Fatalf("archive %s differs from damaged input, read error = %v", archive, err)
							}
						}
					}
					assertArchives(dash, false)
					ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, actor)
					defer client.Close()
					tag := queryCakeParityTag(t, ctx, client, 1, client.EntityID)
					if got := tag["XpLevel"]; got != scenario.wantLevel {
						t.Errorf("live XpLevel = %v, want %d", got, scenario.wantLevel)
					}
					if scenario.wantX != 0 {
						pos, _ := tag["Pos"].(nbt.List)
						if len(pos.Items) != 3 || pos.Items[0] != scenario.wantX {
							t.Errorf("live Pos = %#v, want X = %g", tag["Pos"], scenario.wantX)
						}
					}
					jumpID, _ := server.CustomStatID("jump")
					jumpReceipts := 0
					for _, row := range giveAwardStats(t, client, "after cold player login", func(conformance.Packet) {}) {
						if row.cat == 8 && row.id == jumpID {
							jumpReceipts++
							if row.val != 7 {
								t.Errorf("saved jumps = %d, want 7", row.val)
							}
						}
					}
					if jumpReceipts != 1 {
						t.Errorf("saved jump receipts = %d, want 1", jumpReceipts)
					}
					assertArchives(dash, scenario.wantArchive)
					assertArchives(other, false)
					for file, want := range map[string][]byte{path: scenario.primary, path + "_old": scenario.backup} {
						got, err := os.ReadFile(file)
						if want == nil && os.IsNotExist(err) {
							continue
						}
						if err != nil || !bytes.Equal(got, want) {
							t.Errorf("login changed player file %s (read error %v)", filepath.Base(file), err)
						}
					}
				})
			}
		})
	}
}
