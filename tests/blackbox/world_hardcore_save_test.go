//go:build blackbox

package blackbox

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func checkHardcoreJoin(t *testing.T, client *conformance.PlayClient) {
	t.Helper()
	checkJoinDifficultyLock(t, client, 0)
	for _, p := range client.InitialPackets() {
		if p.ID != server.IDPlayJoinGame {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		if _, err := r.Int(); err != nil {
			t.Fatal(err)
		}
		if flag, err := r.Bool(); err != nil || !flag {
			t.Errorf("Join Game hardcore flag = %t, error %v, want true", flag, err)
		}
		return
	}
	t.Fatal("Join Game packet missing")
}

func checkSavedHardcore(t *testing.T, world string) {
	t.Helper()
	settings := readWorldDifficultySettings(t, world)
	if settings["hardcore"] != int8(1) || settings["difficulty"] != "hard" || settings["locked"] != int8(0) {
		t.Errorf("level.dat difficulty_settings = %#v, want hard, hardcore byte 1 and lock byte 0", settings)
	}
}

func TestWorldHardcoreSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	vanillaDir := t.TempDir()
	properties := map[string]string{"hardcore": "true", "difficulty": "easy"}
	addr, say, wait := vanillaConsole(t, jar, port, properties, nil, vanillaDir)
	client := compactSaveOpen(t, ctx, addr, 776, "HCSource")
	t.Run("vanilla source join", func(t *testing.T) { checkHardcoreJoin(t, client) })
	_ = client.Close()
	say("save-all flush")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla setup exited %d:\n%s", code, vanillaLogTailText(vanillaDir))
	}
	vanillaWorld := filepath.Join(vanillaDir, "world")
	t.Run("vanilla source file", func(t *testing.T) { checkSavedHardcore(t, vanillaWorld) })

	mcgoWorld := filepath.Join(t.TempDir(), "world")
	cpWorld(t, vanillaWorld, mcgoWorld)
	s, addr, stop := nativeSavePublicServer(t, mcgoWorld)
	client = compactSaveOpen(t, ctx, addr, 776, "HCMcGo")
	t.Run("mc-go loads", func(t *testing.T) { checkHardcoreJoin(t, client) })
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")
	cpWorld(t, mcgoWorld, readbackWorld)
	_ = client.Close()
	stop()
	t.Run("mc-go file", func(t *testing.T) { checkSavedHardcore(t, readbackWorld) })

	t.Run("vanilla restores", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no port for vanilla readback")
		}
		// These properties would create a non-hardcore world on a fresh boot.
		properties := map[string]string{"hardcore": "false", "difficulty": "easy"}
		addr, say, wait := vanillaConsole(t, jar, port, properties, nil, readbackDir)
		client := compactSaveOpen(t, ctx, addr, 776, "HCReadback")
		checkHardcoreJoin(t, client)
		_ = client.Close()
		say("save-all flush")
		say("stop")
		if code := wait(); code != 0 {
			t.Fatalf("vanilla readback exited %d:\n%s", code, vanillaLogTailText(readbackDir))
		}
		checkSavedHardcore(t, readbackWorld)
	})
}
