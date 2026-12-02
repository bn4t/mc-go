//go:build blackbox

package blackbox

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/server"
)

func readPlayerSaveNBT(t *testing.T, worldDir, name string) map[string]any {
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
	compound, ok := root.(map[string]any)
	if !ok {
		t.Fatalf("player save root type %T", root)
	}
	return compound
}

func TestPlayerRespawnNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	const actor, defaults = "RespawnRecord", "RespawnDefaults"
	ops := map[string]string{"ops.json": opsJSONFor(actor, defaults)}
	respawn := func(pos []int32, yaw, pitch float32) map[string]any {
		return map[string]any{"dimension": "minecraft:overworld", "pos": pos, "yaw": yaw, "pitch": pitch, "forced": int8(1)}
	}
	fromVanilla := respawn([]int32{0, 0, 0}, 35.5, -12.25)
	defaultAngles := respawn([]int32{-17, -59, 3}, 0, 0)
	check := func(t *testing.T, world, name string, want map[string]any) {
		t.Helper()
		if got := readPlayerSaveNBT(t, world, name)["respawn"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s respawn = %#v, want %#v", name, got, want)
		}
	}
	vanillaDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, nil, ops, vanillaDir)
	client := compactSaveOpen(t, ctx, addr, 776, actor)
	mixedBarrier(t, client, "spawnpoint @s 0 0 0 35.5 -12.25")
	_ = client.Close()
	client = compactSaveOpen(t, ctx, addr, 776, defaults)
	mixedBarrier(t, client, "spawnpoint @s -17 -59 3")
	_ = client.Close()
	say("save-all flush")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla setup exited %d:\n%s", code, vanillaLogTailText(vanillaDir))
	}
	vanillaWorld := filepath.Join(vanillaDir, "world")
	t.Run("vanilla source", func(t *testing.T) {
		check(t, vanillaWorld, actor, fromVanilla)
		check(t, vanillaWorld, defaults, defaultAngles)
	})

	mcgoWorld := filepath.Join(t.TempDir(), "world")
	cpWorld(t, vanillaWorld, mcgoWorld)
	s, addr, stop := nativeSavePublicServer(t, mcgoWorld)
	client = compactSaveOpen(t, ctx, addr, 776, actor)
	other := compactSaveOpen(t, ctx, addr, 776, defaults)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	t.Run("mc-go restores", func(t *testing.T) {
		check(t, mcgoWorld, actor, fromVanilla)
		check(t, mcgoWorld, defaults, defaultAngles)
	})

	fromMcGo := respawn([]int32{19, -60, -24}, -68.5, 15.25)
	mixedBarrier(t, client, "spawnpoint @s 19 -60 -24 -68.5 15.25")
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")
	cpWorld(t, mcgoWorld, readbackWorld)
	_ = client.Close()
	_ = other.Close()
	stop()
	t.Run("mc-go writes", func(t *testing.T) { check(t, readbackWorld, actor, fromMcGo) })

	t.Run("vanilla restores", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for vanilla readback")
		}
		addr, say, wait := vanillaConsole(t, jar, port, nil, ops, readbackDir)
		client := compactSaveOpen(t, ctx, addr, 776, actor)
		// A distinguishable live position proves the file below was written
		// by vanilla after it opened the copied save.
		position := [3]float64{7.5, 0, 9.5}
		teleportToZeroHeight(t, client, position)
		_ = client.Close()
		say("save-all flush")
		say("stop")
		if code := wait(); code != 0 {
			t.Fatalf("vanilla readback exited %d:\n%s", code, vanillaLogTailText(readbackDir))
		}
		checkSavedZeroHeightPosition(t, readbackWorld, actor, position)
		check(t, readbackWorld, actor, fromMcGo)
	})
}
