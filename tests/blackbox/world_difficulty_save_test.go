//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func readWorldDifficultySettings(t *testing.T, worldDir string) map[string]any {
	t.Helper()
	f, err := os.Open(filepath.Join(worldDir, "level.dat"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	root, err := readGzipNBTBlackbox(f)
	if err != nil {
		t.Fatal(err)
	}
	compound, _ := root.(map[string]any)
	data, _ := compound["Data"].(map[string]any)
	settings, ok := data["difficulty_settings"].(map[string]any)
	if !ok {
		t.Fatal("level.dat has no difficulty_settings compound")
	}
	return settings
}

func checkSavedDifficultyLock(t *testing.T, worldDir string, locked int8) {
	t.Helper()
	settings := readWorldDifficultySettings(t, worldDir)
	if settings["difficulty"] != "hard" || settings["locked"] != locked {
		t.Errorf("level.dat difficulty_settings = %#v, want difficulty hard and lock byte %d", settings, locked)
	}
}

func checkJoinDifficultyLock(t *testing.T, client *conformance.PlayClient, locked byte) {
	t.Helper()
	want := []byte{server.DifficultyHard, locked}
	count := 0
	for _, p := range client.InitialPackets() {
		if p.ID == server.IDPlayDifficulty {
			count++
			if !bytes.Equal(p.Data, want) {
				t.Errorf("join difficulty body = %x, want %x", p.Data, want)
			}
		}
	}
	if count != 1 {
		t.Errorf("join difficulty packets = %d, want 1", count)
	}
}

func changeDifficultyLock(t *testing.T, client *conformance.PlayClient, locked byte) {
	t.Helper()
	mixedSend(t, client, server.IDPlayLockDifficultySB, []byte{locked})
	p := mixedWait(t, client, func(p conformance.Packet) bool { return p.ID == server.IDPlayDifficulty })
	if want := []byte{server.DifficultyHard, locked}; !bytes.Equal(p.Data, want) {
		t.Errorf("difficulty body after lock update = %x, want %x", p.Data, want)
	}
}

func TestWorldDifficultyLockSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	const actor = "DifficultyIO"
	properties := map[string]string{"difficulty": "hard"}
	vanillaDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, properties, map[string]string{"ops.json": opsJSONFor(actor)}, vanillaDir)
	client := compactSaveOpen(t, ctx, addr, 776, actor)
	t.Run("vanilla unlocked default", func(t *testing.T) { checkJoinDifficultyLock(t, client, 0) })
	changeDifficultyLock(t, client, 1)
	_ = client.Close()
	say("save-all flush")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla setup exited %d:\n%s", code, vanillaLogTailText(vanillaDir))
	}
	vanillaWorld := filepath.Join(vanillaDir, "world")
	t.Run("vanilla file", func(t *testing.T) { checkSavedDifficultyLock(t, vanillaWorld, 1) })

	mcgoWorld := filepath.Join(t.TempDir(), "world")
	cpWorld(t, vanillaWorld, mcgoWorld)
	s, mcgoAddr, stop := nativeSavePublicServer(t, mcgoWorld)
	client = compactSaveOpen(t, ctx, mcgoAddr, 776, actor)
	t.Run("mc-go loads", func(t *testing.T) { checkJoinDifficultyLock(t, client, 1) })
	changeDifficultyLock(t, client, 0)
	changeDifficultyLock(t, client, 1)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")
	cpWorld(t, mcgoWorld, readbackWorld)
	_ = client.Close()
	stop()
	t.Run("mc-go file", func(t *testing.T) { checkSavedDifficultyLock(t, readbackWorld, 1) })

	t.Run("vanilla loads", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for vanilla readback")
		}
		addr, stop := startVanillaInDir(t, jar, port, properties, nil, readbackDir)
		defer stop()
		client := compactSaveOpen(t, ctx, addr, 776, "DifficultyRead")
		defer client.Close()
		checkJoinDifficultyLock(t, client, 1)
	})
}
