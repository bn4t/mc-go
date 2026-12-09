//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/server"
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
