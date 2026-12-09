//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestDedicatedWorldGeneratorStartupRejectionParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		for _, damage := range []string{
			"missing", "truncated", "missing-overworld", "unknown-overworld-generator", "backup-with-missing-settings",
			"flat-without-layers", "flat-string-layers", "flat-negative-height", "flat-missing-height",
			"flat-excess-total-height", "flat-missing-block", "flat-unknown-block",
		} {
			t.Run(target+"/"+damage, func(t *testing.T) {
				port, ok := freePort()
				if !ok {
					t.Skip("loopback binds blocked")
				}
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				for _, seed := range []int64{71, 72} {
					if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Generator: "flat",
						Seed: seed, Spawn: [3]int{8, -60, 8}}); err != nil {
						t.Fatal(err)
					}
				}
				path := filepath.Join(worldDir, "data", "minecraft", "world_gen_settings.dat")
				switch damage {
				case "backup-with-missing-settings":
					if err := os.Remove(filepath.Join(worldDir, "level.dat")); err != nil {
						t.Fatal(err)
					}
					fallthrough
				case "missing":
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				case "truncated":
					if err := os.WriteFile(path, []byte{0x1f, 0x8b, 0x08}, 0644); err != nil {
						t.Fatal(err)
					}
				default:
					root, options := readWorldGenerationOptions(t, path)
					dimensions := options["dimensions"].(map[string]any)
					overworld := dimensions["minecraft:overworld"].(map[string]any)
					generator := overworld["generator"].(map[string]any)
					switch damage {
					case "missing-overworld":
						delete(dimensions, "minecraft:overworld")
					case "unknown-overworld-generator":
						generator["type"] = "minecraft:nonexistent_generator"
					case "flat-without-layers":
						delete(generator["settings"].(map[string]any), "layers")
					case "flat-string-layers":
						generator["settings"].(map[string]any)["layers"] = nbt.List{Elem: nbt.TagString, Items: []any{"badlayer"}}
					default:
						layers := generator["settings"].(map[string]any)["layers"].(nbt.List)
						layer := layers.Items[0].(map[string]any)
						switch damage {
						case "flat-negative-height":
							layer["height"] = int32(-1)
						case "flat-missing-height":
							delete(layer, "height")
						case "flat-excess-total-height":
							layer["height"] = int32(4062)
						case "flat-missing-block":
							delete(layer, "block")
						case "flat-unknown-block":
							layer["block"] = "minecraft:no_such_block"
						default:
							t.Fatalf("unknown fixture damage %q", damage)
						}
					}
					writeWorldGenerationOptions(t, path, root)
				}
				before := generatorStartupWorldFiles(t, worldDir)
				if damage == "backup-with-missing-settings" {
					backup := filepath.Join(worldDir, "level.dat_old")
					before[filepath.Join(worldDir, "level.dat")] = before[backup]
					delete(before, backup)
				}
				writeVanillaServerDir(t, dir, port, map[string]string{"server-ip": "127.0.0.1"}, nil)
				command := []string{"java", "-jar", jar, "--nogui"}
				if target == "mc-go" {
					binary := os.Getenv("MCGO_DEDICATED_CONSOLE_BINARY")
					if binary == "" {
						t.Skip("set MCGO_DEDICATED_CONSOLE_BINARY to a built mc-go executable")
					}
					path, err := filepath.Abs(binary)
					if err != nil {
						t.Fatal(err)
					}
					command = []string{path, "-server-dir", dir, "-save-interval", "0"}
				}
				addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
				checkGeneratorStartupRejection(t, dir, addr, command)
				got := generatorStartupWorldFiles(t, worldDir)
				for path, data := range before {
					if actual, ok := got[path]; !ok || !bytes.Equal(actual, data) {
						t.Errorf("wrong file after startup rejection: %s", path)
					}
				}
				for path := range got {
					if _, ok := before[path]; !ok {
						t.Errorf("unexpected file after startup rejection: %s", path)
					}
				}
			})
		}
	}
}

func generatorStartupWorldFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path == filepath.Join(dir, "session.lock") {
			return err
		}
		data, err := os.ReadFile(path)
		if err == nil {
			files[path] = data
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func checkGeneratorStartupRejection(t *testing.T, dir, addr string, command []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir = dir
	var out []byte
	var err error
	done := make(chan struct{})
	go func() {
		out, err = cmd.CombinedOutput()
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			if ctx.Err() != nil || !strings.Contains(string(out), "Overworld settings missing") {
				t.Fatalf("expected unavailable Overworld generator, process error %v:\n%s", err, tail(out, 4000))
			}
			t.Logf("startup exited with %v after reporting unavailable Overworld settings", err)
			return
		case <-ticker.C:
			if probeStatus(addr) {
				t.Error("server answered Status with unavailable saved Overworld settings")
				return
			}
		}
	}
}
