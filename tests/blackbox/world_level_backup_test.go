//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestWorldLevelBackupSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	withEffectiveSpawnServers(t, func(t *testing.T, addr, worldDir string, _ func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer client.Close()
		levelPath := filepath.Join(worldDir, "level.dat")
		save := func(spawn savedWorldSpawn) []byte {
			t.Helper()
			movingBorderReply(t, capturePlayCommand(t, client, spawn.command()), "commands.setworldspawn.success")
			movingBorderReply(t, capturePlayCommand(t, client, "save-all flush"), "commands.save.success")
			checkSavedWorldSpawn(t, worldDir, spawn)
			raw, err := os.ReadFile(levelPath)
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}
		firstSpawn := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{8, -60, 9}, yaw: -37.5, pitch: 6.25}
		secondSpawn := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{-9, -60, 4}, yaw: 19.5, pitch: -8.25}
		first := save(firstSpawn)
		current := save(secondSpawn)
		previous, err := os.ReadFile(levelPath + "_old")
		if err != nil {
			t.Fatalf("previous level metadata after second save: %v", err)
		}
		if !bytes.Equal(previous, first) || bytes.Equal(previous, current) {
			t.Fatal("level.dat_old does not contain the exact prior save")
		}
		t.Logf("backup retained all %d bytes of the save with spawn %+v", len(previous), firstSpawn)

		// Copy the explicit save cut while the source is still running.
		// Shutdown would perform another save and rotate the backup again.
		readbackDir := t.TempDir()
		readbackWorld := filepath.Join(readbackDir, "world")
		cpWorld(t, worldDir, readbackWorld)
		if err := os.WriteFile(filepath.Join(readbackWorld, "level.dat"), []byte{0x1f, 0x8b, 0x08}, 0o644); err != nil {
			t.Fatal(err)
		}
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for vanilla readback")
		}
		reload, stop := startVanillaInDir(t, jar, port, map[string]string{
			"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2",
		}, nil, readbackDir)
		defer stop()
		reader, pr, pw := joinPlayBlackboxView(t, reload, "LevelBackupCheck", 2)
		defer reader.Close()
		checkWorldSpawnPacket(t, reader, pr, pw, firstSpawn)
		checkSavedWorldSpawn(t, readbackWorld, firstSpawn)
	})
}

func TestWorldLevelBackupStartupParity(t *testing.T) {
	jar := blackboxJar(t)
	const primary = "level.dat"
	const backup = "level.dat_old"
	properties := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2"}
	older := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{8, -60, 9}, yaw: -37.5, pitch: 6.25}
	newer := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{-9, -60, 4}, yaw: 19.5, pitch: -8.25}
	source := t.TempDir()
	for _, spawn := range []savedWorldSpawn{older, newer} {
		if err := world.WriteLevel(world.LevelData{
			Dir: source, LevelName: "world", GameType: server.GameModeAdventure, Seed: 1,
			SpawnDimension: spawn.dimension, Spawn: [3]int{int(spawn.pos[0]), int(spawn.pos[1]), int(spawn.pos[2])},
			SpawnYaw: spawn.yaw, SpawnPitch: spawn.pitch,
		}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(t *testing.T, path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	previous, latest := read(t, filepath.Join(source, backup)), read(t, filepath.Join(source, primary))
	bad := []byte{0x1f, 0x8b, 0x08}
	badBackup := append([]byte(nil), bad[:2]...)

	for _, tc := range []struct {
		name string
		want savedWorldSpawn
	}{
		{"healthy", newer}, {"truncated", older}, {"missing", older}, {"both-damaged", savedWorldSpawn{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, native := range []bool{true, false} {
				name := "mc-go"
				if native {
					name = "vanilla"
				}
				t.Run(name, func(t *testing.T) {
					dir := t.TempDir()
					worldDir := filepath.Join(dir, "world")
					cpWorld(t, source, worldDir)
					primaryPath, backupPath := filepath.Join(worldDir, primary), filepath.Join(worldDir, backup)
					if tc.name == "missing" {
						if err := os.Remove(primaryPath); err != nil {
							t.Fatal(err)
						}
					} else if tc.name != "healthy" {
						if err := os.WriteFile(primaryPath, bad, 0o600); err != nil {
							t.Fatal(err)
						}
					}
					if tc.name == "both-damaged" {
						if err := os.WriteFile(backupPath, badBackup, 0o600); err != nil {
							t.Fatal(err)
						}
						if native {
							port, ok := freePort()
							if !ok {
								t.Skip("loopback binds blocked")
							}
							writeVanillaServerDir(t, dir, port, properties, nil)
							ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
							defer cancel()
							cmd := exec.CommandContext(ctx, "java", "-jar", jar, "--nogui")
							cmd.Dir = dir
							out, err := cmd.CombinedOutput()
							if ctx.Err() != nil || !bytes.Contains(out, []byte("Failed to load world data")) {
								t.Fatalf("expected failed vanilla startup, process error %v:\n%s", err, tail(out, 3000))
							}
						} else {
							s := server.New("127.0.0.1:0")
							s.WorldDir = worldDir
							defer s.Stop()
							if err := s.Start(); err == nil {
								t.Fatal("server started with two unreadable metadata files")
							}
						}
						if !bytes.Equal(read(t, primaryPath), bad) || !bytes.Equal(read(t, backupPath), badBackup) {
							t.Fatal("failed startup changed the unreadable files")
						}
						return
					}

					var addr string
					if native {
						port, ok := freePort()
						if !ok {
							t.Skip("loopback binds blocked")
						}
						var stop func()
						addr, stop = startVanillaInDir(t, jar, port, properties, nil, dir)
						defer stop()
					} else {
						listener, err := net.Listen("tcp", "127.0.0.1:0")
						if err != nil {
							t.Skipf("loopback unavailable: %v", err)
						}
						defer listener.Close()
						addr = listener.Addr().String()
						s := server.New(addr)
						s.WorldDir, s.GameMode = worldDir, server.GameModeAdventure
						s.ViewDistance, s.SimulationDistance = 2, 2
						defer s.Stop()
						if err := s.Start(); err != nil {
							t.Fatalf("startup error: %v", err)
						}
						go func() { _ = s.Serve(listener) }()
					}
					c, pr, pw := joinPlayBlackboxView(t, addr, "LevelBackupCheck", 2)
					defer c.Close()
					checkWorldSpawnPacket(t, c, pr, pw, tc.want)
					checkSavedWorldSpawn(t, worldDir, tc.want)
					wantBytes := previous
					if tc.name == "healthy" {
						wantBytes = latest
					}
					if native {
						// Vanilla re-encodes the selected metadata during startup.
						checkSavedWorldSpawnFile(t, backupPath, tc.want)
					} else {
						if !bytes.Equal(read(t, primaryPath), wantBytes) {
							t.Error("primary does not contain the exact selected metadata bytes")
						}
						if tc.name == "healthy" {
							if !bytes.Equal(read(t, backupPath), previous) {
								t.Error("startup with a healthy primary changed the backup")
							}
						} else if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
							t.Errorf("recovered backup stat error = %v, want missing file", err)
						}
					}
					archives, err := filepath.Glob(primaryPath + "_corrupted_*")
					if err != nil {
						t.Fatal(err)
					}
					if tc.name == "truncated" {
						if len(archives) != 1 || !bytes.Equal(read(t, archives[0]), bad) {
							t.Errorf("expected one archive of the damaged primary, found %v", archives)
						}
					} else if len(archives) != 0 {
						t.Errorf("unexpected damaged-primary archives: %v", archives)
					}
				})
			}
		})
	}
}
