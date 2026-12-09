//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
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
