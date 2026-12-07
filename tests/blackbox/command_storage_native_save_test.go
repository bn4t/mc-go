//go:build blackbox

package blackbox

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestCommandStorageNativeSaveParity(t *testing.T) {
	const player = "StorageNative"
	goWorld := filepath.Join(t.TempDir(), "world")
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(player)}
	targets := requireBlackboxFiles(t, props, ops, func(s *server.Server) {
		s.WorldDir = goWorld
		s.SetOpLevel(player, 4)
	})
	defer targets.cleanup()

	toGo, toVanilla := filepath.Join(t.TempDir(), "world"), t.TempDir()
	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, player)
			d := movingBorderDriver{t: t, ctx: t.Context(), client: peer}
			for _, cmd := range []string{
				`data merge storage customns:trail {counter:-12,nested:{labels:["one","two"]},bytes:[B;1b,-2b]}`,
				`data merge storage customns:gone {sentinel:1}`,
				`data remove storage customns:gone sentinel`,
				`data merge storage scores:secondary/nested {present:1b}`,
				`data merge storage discarded:empty {sentinel:1}`,
				`data merge storage default_ns {canonical:1b}`,
				`data remove storage discarded:empty sentinel`,
			} {
				movingBorderReply(t, d.command(cmd), "commands.data.storage.modified")
			}
			movingBorderReply(t, d.command("data get storage read_only:absent"), "commands.data.storage.query")
			movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
			checkCommandStorage(t, target.world, false)
			if target.name == "vanilla" {
				cpWorld(t, target.world, toGo)
			} else {
				cpWorld(t, target.world, filepath.Join(toVanilla, "world"))
			}
		})
	}
	if t.Failed() {
		return
	}
	targets.cleanup()
	t.Run("vanilla-to-go", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, toGo)
		defer stop()
		s.SetOpLevel(player, 4)
		checkColdCommandStorage(t, addr, toGo, player)
	})
	t.Run("go-to-vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, ops, toVanilla)
		defer stop()
		checkColdCommandStorage(t, addr, filepath.Join(toVanilla, "world"), player)
	})
}

func checkColdCommandStorage(t *testing.T, addr, world, player string) {
	t.Helper()
	peer := openChatTestPeer(t, addr, player)
	d := movingBorderDriver{t: t, ctx: t.Context(), client: peer}
	for _, step := range []struct{ command, key string }{
		{`data get storage default_ns canonical`, "commands.data.storage.query"},
		{`data get storage customns:trail nested.labels[1]`, "commands.data.storage.query"},
		{`data get storage customns:gone sentinel`, "arguments.nbtpath.nothing_found"},
		{`data modify storage customns:trail copy set from storage scores:secondary/nested present`, "commands.data.storage.modified"},
		{`data remove storage scores:secondary/nested present`, "commands.data.storage.modified"},
		{"save-all flush", "commands.save.success"},
	} {
		movingBorderReply(t, d.command(step.command), step.key)
	}
	checkCommandStorage(t, world, true)
}

func checkCommandStorage(t *testing.T, world string, changed bool) {
	t.Helper()
	trail := map[string]any{
		"counter": int32(-12),
		"nested":  map[string]any{"labels": nbt.List{Elem: nbt.TagString, Items: []any{"one", "two"}}},
		"bytes":   []byte{1, 254},
	}
	secondary := map[string]any{"secondary/nested": map[string]any{"present": int8(1)}}
	if changed {
		trail["copy"] = int8(1)
		secondary = map[string]any{}
	}
	for namespace, contents := range map[string]map[string]any{
		"customns": {"trail": trail}, "scores": secondary, "discarded": {},
		"minecraft": {"default_ns": map[string]any{"canonical": int8(1)}},
	} {
		file := filepath.Join(world, "data", namespace, "command_storage.dat")
		f, err := os.Open(file)
		if err != nil {
			t.Errorf("read %s: %v", namespace, err)
			continue
		}
		raw, err := readGzipNBTBlackbox(f)
		f.Close()
		if err != nil {
			t.Errorf("decode %s: %v", namespace, err)
			continue
		}
		want := map[string]any{"DataVersion": int32(4903), "data": map[string]any{"contents": contents}}
		if !reflect.DeepEqual(raw, want) {
			t.Errorf("%s storage = %#v, want %#v", namespace, raw, want)
		}
	}
	if _, err := os.Stat(filepath.Join(world, "data", "read_only", "command_storage.dat")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("read of an absent namespace created a file or gave unexpected error: %v", err)
	}
}
