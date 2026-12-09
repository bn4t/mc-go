//go:build blackbox

package blackbox

import (
	"os"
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
				writeBiomeTestPack(t, files, "a_tags", pack.archive, map[string]string{
					"data/parity/tags/worldgen/biome/meadow.json":     `{"values":["parity:dry_meadow","minecraft:plains"]}`,
					"data/parity/tags/worldgen/biome/nested.json":     `{"values":["#parity:meadow","minecraft:forest",{"id":"#parity:missing","required":false}]}`,
					"data/parity/tags/worldgen/biome/unresolved.json": `{"values":["#parity:missing"]}`,
				})
				writeBiomeTestPack(t, files, "z_override", !pack.archive, map[string]string{
					"data/parity/tags/worldgen/biome/meadow.json":       `{"values":["minecraft:desert","parity:dry_meadow"]}`,
					"data/minecraft/tags/worldgen/biome/is_forest.json": `{"replace":true,"values":["parity:dry_meadow","minecraft:forest"]}`,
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
				for tag, members := range map[string][]int32{
					"parity:meadow":       {16, 41, 14},
					"parity:nested":       {16, 41, 14, 22},
					"minecraft:is_forest": {16, 22},
				} {
					if !slices.Equal(tags[tag], members) {
						t.Errorf("%s members = %v, want %v", tag, tags[tag], members)
					}
				}
				if _, present := tags["parity:unresolved"]; present {
					t.Error("sent a tag with an unresolved required tag reference")
				}
				if !slices.Contains(tags["minecraft:has_structure/mineshaft"], int32(id)) {
					t.Error("mineshaft tag omitted a member of the replaced forest tag")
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

func TestBiomeTagsWithoutBiomeDefinitionsParity(t *testing.T) {
	const archive = "tags_only.zip"
	files := make(map[string]string)
	writeBiomeTestPack(t, files, "tags_only", true, map[string]string{
		"data/parity/tags/worldgen/biome/grassland.json": `{"values":["minecraft:plains","minecraft:sunflower_plains"]}`,
	})
	dir := t.TempDir()
	packDir := filepath.Join(dir, "datapacks")
	if err := os.MkdirAll(packDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, archive), []byte(files["world/datapacks/"+archive]), 0644); err != nil {
		t.Fatal(err)
	}
	targets := requireBlackboxFiles(t, nil, files, func(s *server.Server) { s.WorldDir = dir })
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			rows, tags := readSelectedRegistryStream(t, target.addr, []packStrings{{"minecraft", "core", "26.2"}})
			const registry = "minecraft:worldgen/biome"
			index := slices.IndexFunc(rows, func(row configRegistryReceipt) bool { return row.key == registry })
			if index < 0 || len(rows[index].entries) != 66 {
				t.Fatal("expected the built-in biome registry")
			}
			entries := rows[index].entries
			want := []int32{
				int32(slices.IndexFunc(entries, func(row configRegistryEntry) bool { return row.name == "minecraft:plains" })),
				int32(slices.IndexFunc(entries, func(row configRegistryEntry) bool { return row.name == "minecraft:sunflower_plains" })),
			}
			if want[0] < 0 || want[1] < 0 || !slices.Equal(tags[registry]["parity:grassland"], want) {
				t.Errorf("tags-only pack members = %v, want %v", tags[registry]["parity:grassland"], want)
			}
		})
	}
}
