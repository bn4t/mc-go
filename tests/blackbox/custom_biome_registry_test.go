//go:build blackbox

package blackbox

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestDedicatedCustomBiomeRegistryParity(t *testing.T) {
	const biome = "parity:dry_meadow"
	const registry = "minecraft:worldgen/biome"
	jar := blackboxJar(t)
	for _, pack := range []struct {
		name    string
		archive bool
	}{{"folder", false}, {"zip", true}} {
		var officialTags map[string][]int32
		for _, target := range []string{"vanilla", "mc-go"} {
			t.Run(pack.name+"/"+target, func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				preset := world.DefaultFlatPreset()
				preset.Biome = biome
				if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Generator: "flat",
					Flat: preset, Seed: 72, Spawn: [3]int{8, -60, 8}}); err != nil {
					t.Fatal(err)
				}
				files := map[string]string{}
				addFlatBiomePack(t, files, "biome_pin", pack.archive)
				writeVanillaServerDir(t, dir, port, dedicatedConsoleProperties(rconPort, false), files)
				var addr string
				var wait func() int
				if target == "vanilla" {
					addr, _, wait = vanillaConsoleExisting(t, jar, port, dir)
				} else {
					process := startDedicatedConsole(t, dir, port)
					addr, wait = process.addr, process.wait
				}
				core := []packStrings{{"minecraft", "core", "26.2"}}
				var known []registryWireEntry
				for _, shape := range collectRegistryWireShapes(t, addr, core) {
					if shape.key == registry {
						known = shape.entries
					}
				}
				knownID := slices.IndexFunc(known, func(entry registryWireEntry) bool { return entry.name == biome })
				if knownID < 0 || !known[knownID].inline {
					t.Errorf("known core biome registry has no inline row for %s", biome)
				}
				client := openChatTestPeer(t, addr, "BiomeRegistry")
				names := client.RegistryEntries(registry)
				id := slices.Index(names, biome)
				if id != 16 || id != knownID || len(names) != 67 {
					t.Fatalf("biome registry has %d rows, custom id %d, known-core id %d", len(names), id, knownID)
				}
				var payload any
				var tags map[string][]int32
				for _, packet := range client.ConfigurationPackets() {
					switch packet.ID {
					case server.IDConfigRegistryData:
						rows := decodeSelectedRegistry(t, packet.Data)
						if rows.key == registry {
							payload = rows.entries[id].payload
						}
					case server.IDConfigUpdateTags:
						tags = decodeConfigurationTags(t, packet.Data)[registry]
					}
				}
				want := map[string]any{
					"has_precipitation": int8(0), "temperature": float32(0.9), "downfall": float32(0.15),
					"effects":    map[string]any{"water_color": "#377bbb"},
					"attributes": map[string]any{"minecraft:visual/sky_color": "#314159"},
				}
				if !reflect.DeepEqual(payload, want) {
					t.Errorf("wire biome = %#v, want %#v", payload, want)
				}
				if len(tags) == 0 {
					t.Fatal("missing biome tags")
				}
				if target == "vanilla" {
					officialTags = tags
				} else if !reflect.DeepEqual(tags, officialTags) {
					t.Errorf("biome tag IDs differ from vanilla")
				}
				t.Logf("biome registry has %d rows, %s id %d, payload %#v", len(names), biome, id, payload)
				checked := 0
				for _, packet := range client.InitialPackets() {
					if packet.ID != server.IDPlayChunkData {
						continue
					}
					shape := conformance.ChunkShape{Sections: 24, BlockStates: 32366, Biomes: len(names)}
					chunk, err := conformance.DecodeChunk(776, packet.Data, shape)
					if err != nil {
						t.Fatal(err)
					}
					for _, cell := range chunk.Biomes {
						if cell != int32(id) {
							t.Fatalf("chunk (%d,%d) biome id %d, want %d", chunk.X, chunk.Z, cell, id)
						}
					}
					checked++
				}
				if checked == 0 {
					t.Fatal("no opening chunks to check for the custom biome")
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
