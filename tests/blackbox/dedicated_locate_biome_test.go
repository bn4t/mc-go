//go:build blackbox

package blackbox

import (
	"bytes"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestDedicatedLocateDatapackBiomeParity(t *testing.T) {
	const profile = "BiomeLocatePin"
	const biome = "parity:dry_meadow"
	const at = "execute positioned 14.25 -60 11.75 run locate biome "
	const success = "commands.locate.biome.success"
	cases := []struct{ command, key, label string }{
		{at + biome, success, biome},
		{at + "#parity:meadow", success, "#parity:meadow (" + biome + ")"},
		{at + "#:is_forest", success, "#minecraft:is_forest (" + biome + ")"},
		{"locate biome #parity:empty", "commands.locate.biome.not_found", ""},
		{"locate biome #parity:missing", "argument.resource_tag.not_found", ""},
		{"locate biome parity:not_a_biome", "argument.resource.not_found", ""},
		{"locate biome #parity:meadow!", "command.expected.separator", ""},
		{"locate biome #parity:meadow extra", "command.unknown.argument", ""},
	}
	jar := blackboxJar(t)
	oracle := make(map[string][]any, len(cases))
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			preset := world.DefaultFlatPreset()
			preset.Biome = biome
			if err := world.WriteLevel(world.LevelData{Dir: filepath.Join(dir, "world"), LevelName: "world",
				Generator: "flat", Flat: preset, Seed: 72, Spawn: [3]int{8, -60, 8}}); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{"ops.json": opsJSONFor(profile)}
			addFlatBiomePack(t, files, "biome_pin", false)
			writeBiomeTestPack(t, files, "z_tags", true, map[string]string{
				"data/parity/tags/worldgen/biome/meadow.json":       `{"values":["parity:dry_meadow","minecraft:plains"]}`,
				"data/parity/tags/worldgen/biome/empty.json":        `{"values":[]}`,
				"data/minecraft/tags/worldgen/biome/is_forest.json": `{"replace":true,"values":["parity:dry_meadow"]}`,
			})
			writeVanillaServerDir(t, dir, port, dedicatedConsoleProperties(rconPort, false), files)
			var addr string
			var wait func() int
			if target == "vanilla" {
				addr, _, wait = vanillaConsoleExisting(t, jar, port, dir)
			} else {
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
			}
			peer := openChatTestPeer(t, addr, profile)
			for _, tc := range cases {
				var components []any
				found := false
				for _, packet := range capturePlayCommand(t, peer, tc.command) {
					if packet.ID != server.IDPlaySystemChatCB {
						continue
					}
					body, err := nbt.ReadUnnamed(bytes.NewReader(packet.Data))
					if err != nil {
						t.Fatal(err)
					}
					components = append(components, body)
					if containsCommandTranslation(body, tc.key) {
						found = true
						if tc.label != "" {
							assertLocateBiomeResult(t, body, tc.label)
						}
					}
				}
				if !found {
					t.Errorf("%q expected reply %q, got %#v", tc.command, tc.key, components)
				}
				if target == "vanilla" {
					oracle[tc.command] = components
				} else if !reflect.DeepEqual(components, oracle[tc.command]) {
					t.Errorf("%q reply = %#v, want vanilla %#v", tc.command, components, oracle[tc.command])
				}
			}
			control := dedicatedConsoleRCON(t, rconPort)
			checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
		})
	}
}

func assertLocateBiomeResult(t *testing.T, body any, label string) {
	t.Helper()
	root, _ := body.(map[string]any)
	args := nbtArgs(root)
	if len(args) != 3 || unwrapComponentArgument(args[0]) != label || unwrapComponentArgument(args[2]) != int32(0) {
		t.Errorf("located biome result %#v, want %q at zero distance", body, label)
		return
	}
	position, _ := args[1].(map[string]any)
	click, _ := position["click_event"].(map[string]any)
	if click["action"] != "suggest_command" || click["command"] != "/tp @s 14 -60 11" {
		t.Errorf("locate click event = %#v, want a teleport to the command source", click)
	}
}
