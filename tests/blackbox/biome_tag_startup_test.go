//go:build blackbox

package blackbox

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"mc-go/internal/world"
)

func TestDedicatedRequiredBiomeTagStartupParity(t *testing.T) {
	const tagPath = "data/parity/tags/worldgen/biome/meadow.json"
	const registry = "minecraft:worldgen/biome"
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		for _, tc := range []struct {
			name        string
			entry       string
			replacement bool
			want        string
		}{
			{name: "required", entry: `"parity:missing"`},
			{name: "optional", entry: `{"id":"parity:missing","required":false}`, want: "minecraft:plains"},
			{name: "replaced", entry: `"parity:missing"`, replacement: true, want: "minecraft:forest"},
		} {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Generator: "flat",
					Seed: 72, Spawn: [3]int{8, -60, 8}}); err != nil {
					t.Fatal(err)
				}
				files := make(map[string]string)
				writeBiomeTestPack(t, files, "a_tag", false, map[string]string{
					tagPath: `{"values":[` + tc.entry + `,"minecraft:plains"]}`,
				})
				if tc.replacement {
					writeBiomeTestPack(t, files, "z_replacement", true, map[string]string{
						tagPath: `{"replace":true,"values":["minecraft:forest"]}`,
					})
				}
				writeVanillaServerDir(t, dir, port, dedicatedConsoleProperties(rconPort, false), files)
				if tc.want == "" {
					before := startupWorldFiles(t, worldDir)
					addr := fmt.Sprintf("127.0.0.1:%d", port)
					cmd := dedicatedStartupCommand(t, target, jar, dir)
					if err := checkStartupRejection(t, dir, addr, cmd, "unbound values in registry", registry, "[parity:missing]"); err != nil {
						t.Errorf("startup refusal should exit cleanly, got %v", err)
					}
					if after := startupWorldFiles(t, worldDir); !reflect.DeepEqual(before, after) {
						t.Error("startup refusal changed native world files")
					}
					return
				}
				var addr string
				var wait func() int
				if target == "vanilla" {
					addr, _, wait = vanillaConsoleExisting(t, jar, port, dir)
				} else {
					process := startDedicatedConsole(t, dir, port)
					addr, wait = process.addr, process.wait
				}
				rows, tags := readSelectedRegistryStream(t, addr, []packStrings{{"minecraft", "core", "26.2"}})
				index := slices.IndexFunc(rows, func(row configRegistryReceipt) bool { return row.key == registry })
				if index < 0 {
					t.Fatal("missing biome registry")
				}
				id := slices.IndexFunc(rows[index].entries, func(row configRegistryEntry) bool { return row.name == tc.want })
				if got := tags[registry]["parity:meadow"]; id < 0 || !slices.Equal(got, []int32{int32(id)}) {
					t.Errorf("biome tag members = %v, want only %s (id %d)", got, tc.want, id)
				}
				control := dedicatedConsoleRCON(t, rconPort)
				checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
				if code := wait(); code != 0 {
					t.Fatalf("RCON stop exited with code %d", code)
				}
			})
		}
	}
}
