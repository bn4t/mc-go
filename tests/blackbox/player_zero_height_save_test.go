//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func checkSavedZeroHeightPosition(t *testing.T, worldDir, name string, want [3]float64) {
	t.Helper()
	uuid := server.DashUUID(server.OfflineUUID(name))
	f, err := os.Open(filepath.Join(worldDir, "players", "data", uuid+".dat"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	root, err := readGzipNBTBlackbox(f)
	if err != nil {
		t.Fatal(err)
	}
	compound, _ := root.(map[string]any)
	pos, _ := compound["Pos"].(nbt.List)
	if compound["Dimension"] != "minecraft:overworld" || pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{want[0], want[1], want[2]}) {
		t.Fatalf("saved dimension = %v, Pos = %#v, want overworld %v", compound["Dimension"], pos, want)
	}
}

func checkZeroHeightJoin(t *testing.T, client *conformance.PlayClient, want [3]float64, wantCenter [2]int32) {
	t.Helper()
	packets := client.InitialPackets()
	if center, err := liveWindowCenter(packets); err != nil || center != wantCenter {
		t.Errorf("join center = %v, error %v, want %v", center, err, wantCenter)
	}
	for _, packet := range packets {
		if packet.ID == server.IDPlaySyncPos {
			x, y, z, ok := parseSyncPos(packet.Data)
			if got := [3]float64{x, y, z}; !ok || got != want {
				t.Errorf("join position = %v, valid=%t, want %v", got, ok, want)
			}
			return
		}
	}
	t.Error("join position packet missing")
}

func teleportToZeroHeight(t *testing.T, client *conformance.PlayClient, want [3]float64) {
	t.Helper()
	if err := client.Command(fmt.Sprintf("tp @s %g %g %g 85 15", want[0], want[1], want[2])); err != nil {
		t.Fatal(err)
	}
	packet := mixedWait(t, client, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
	x, y, z, ok := parseSyncPos(packet.Data)
	if got := [3]float64{x, y, z}; !ok || got != want {
		t.Fatalf("source position = %v, valid=%t, want %v", got, ok, want)
	}
}

func TestPlayerZeroHeightNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	const player = "ZeroHeight"
	ops := map[string]string{"ops.json": opsJSONFor(player)}
	fromVanilla := [3]float64{-16.5, 0, -0.5}
	vanillaDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, nil, ops, vanillaDir)
	client := compactSaveOpen(t, ctx, addr, 776, player)
	teleportToZeroHeight(t, client, fromVanilla)
	_ = client.Close()
	say("save-all flush")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla setup exited %d:\n%s", code, vanillaLogTailText(vanillaDir))
	}
	vanillaWorld := filepath.Join(vanillaDir, "world")
	checkSavedZeroHeightPosition(t, vanillaWorld, player, fromVanilla)

	mcgoWorld := filepath.Join(t.TempDir(), "world")
	cpWorld(t, vanillaWorld, mcgoWorld)
	s, mcgoAddr, stop := nativeSavePublicServer(t, mcgoWorld)
	client = compactSaveOpen(t, ctx, mcgoAddr, 776, player)
	t.Run("mc-go loads", func(t *testing.T) { checkZeroHeightJoin(t, client, fromVanilla, [2]int32{-2, -1}) })

	fromMcGo := [3]float64{31.75, 0, -32.5}
	teleportToZeroHeight(t, client, fromMcGo)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")
	cpWorld(t, mcgoWorld, readbackWorld)
	_ = client.Close()
	stop()
	checkSavedZeroHeightPosition(t, readbackWorld, player, fromMcGo)

	t.Run("vanilla loads", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for vanilla readback")
		}
		addr, stop := startVanillaInDir(t, jar, port, nil, ops, readbackDir)
		defer stop()
		client := compactSaveOpen(t, ctx, addr, 776, player)
		defer client.Close()
		checkZeroHeightJoin(t, client, fromMcGo, [2]int32{1, -3})
	})
}
