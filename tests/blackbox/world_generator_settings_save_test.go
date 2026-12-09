//go:build blackbox

package blackbox

import (
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestDedicatedWorldGeneratorSettingsSaveParity(t *testing.T) {
	const profile = "GeneratorProbe"
	const configuredLayers = `{"biome":"minecraft:deep_dark","layers":[{"block":"minecraft:bedrock","height":1},{"block":"minecraft:blue_wool","height":3}]}`
	configuredPreset := &world.FlatPreset{Biome: "minecraft:deep_dark", Layers: []world.FlatLayer{
		{Block: "minecraft:bedrock", Height: 1}, {Block: "minecraft:blue_wool", Height: 3},
	}}
	savedPreset := &world.FlatPreset{Biome: "minecraft:the_void", Layers: []world.FlatLayer{
		{Block: "minecraft:bedrock", Height: 1}, {Block: "minecraft:gold_block", Height: 3},
	}}
	cases := []struct {
		name                 string
		configuredType       string
		configuredStructures bool
		existing             bool
		seed                 int64
		structures           bool
		preset               *world.FlatPreset
		surface              string
	}{
		{name: "saved-type", configuredType: "normal", configuredStructures: true, existing: true,
			seed: 0, structures: false, preset: savedPreset, surface: "gold_block"},
		{name: "saved-flat-preset", configuredType: "flat", configuredStructures: false, existing: true,
			seed: 813, structures: true, surface: "grass_block"},
		{name: "new-world", configuredType: "flat", configuredStructures: true,
			seed: 71, structures: true, preset: configuredPreset, surface: "blue_wool"},
	}
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		for _, tc := range cases {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				if tc.existing {
					err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Generator: "flat",
						Seed: tc.seed, GenerateStructures: tc.structures, Flat: tc.preset, Spawn: [3]int{8, -60, 8}})
					if err != nil {
						t.Fatal(err)
					}
				}
				props := dedicatedConsoleProperties(rconPort, false)
				props["level-type"] = "minecraft:" + tc.configuredType
				props["level-seed"] = "71"
				props["generate-structures"] = strconv.FormatBool(tc.configuredStructures)
				props["generator-settings"] = configuredLayers
				writeVanillaServerDir(t, dir, port, props, map[string]string{"ops.json": opsJSONFor(profile)})
				var addr string
				var wait func() int
				if target == "vanilla" {
					addr, _, wait = vanillaConsoleExisting(t, jar, port, dir)
				} else {
					process := startDedicatedConsole(t, dir, port)
					addr, wait = process.addr, process.wait
				}
				peer := openChatTestPeer(t, addr, profile)
				biome := "minecraft:the_void"
				if tc.preset != nil {
					biome = tc.preset.Biome
				}
				command := "execute if block ~ -61 ~ minecraft:" + tc.surface + " if biome ~ -61 ~ " + biome
				var reply string
				for _, packet := range capturePlayCommand(t, peer, command) {
					if packet.ID == server.IDPlaySystemChatCB {
						reply = chatKey(packet.Data)
					}
				}
				if reply != "commands.execute.conditional.pass" {
					t.Errorf("%s reply = %q, want a matching block and biome in fresh terrain", command, reply)
				}
				control := dedicatedConsoleRCON(t, rconPort)
				checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
				if code := wait(); code != 0 {
					t.Fatalf("RCON stop exited with code %d", code)
				}
				meta, err := world.ReadLevel(worldDir)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("saved generator=%s seed=%d structures=%t flat=%+v", meta.Generator, meta.Seed, meta.GenerateStructures, meta.Flat)
				if !meta.HasSeed || meta.Seed != tc.seed || meta.Generator != "flat" ||
					!meta.HasGenerateStructures || meta.GenerateStructures != tc.structures || !reflect.DeepEqual(meta.Flat, tc.preset) {
					t.Errorf("want flat generator with seed=%d structures=%t preset=%+v", tc.seed, tc.structures, tc.preset)
				}
			})
		}
	}
}
