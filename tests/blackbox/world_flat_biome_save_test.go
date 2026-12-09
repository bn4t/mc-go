//go:build blackbox

package blackbox

import (
	"archive/zip"
	"bytes"
	"path/filepath"
	"testing"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestDedicatedFlatBiomeSaveParity(t *testing.T) {
	const profile = "FlatBiomeProbe"
	const custom = "parity:dry_meadow"
	const plains = "minecraft:plains"
	const pack = "biome_pin"
	cases := []struct {
		name     string
		biome    string
		want     string
		folder   bool
		archive  bool
		disabled bool
	}{
		{name: "missing", want: plains},
		{name: "unknown", biome: "minecraft:nonexistent_biome", want: plains},
		{name: "unqualified", biome: "deep_dark", want: "minecraft:deep_dark"},
		{name: "enabled-folder", biome: custom, want: custom, folder: true},
		{name: "disabled-folder", biome: custom, want: plains, folder: true, disabled: true},
		{name: "discovered-archive", biome: custom, want: custom, archive: true},
	}
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		for _, tc := range cases {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				path := filepath.Join(worldDir, "data", "minecraft", "world_gen_settings.dat")
				packs := world.DefaultDataPacks()
				if tc.disabled {
					packs.Disabled = append(packs.Disabled, "file/"+pack)
				}
				if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Generator: "flat",
					Seed: 72, Spawn: [3]int{8, -60, 8}, DataPacks: &packs}); err != nil {
					t.Fatal(err)
				}
				root, data := readWorldGenerationOptions(t, path)
				settings := flatWorldGenerationSettings(data)
				if tc.biome == "" {
					delete(settings, "biome")
				} else {
					settings["biome"] = tc.biome
				}
				writeWorldGenerationOptions(t, path, root)
				files := map[string]string{"ops.json": opsJSONFor(profile)}
				if tc.folder || tc.archive {
					addFlatBiomePack(t, files, pack, tc.archive)
				}
				writeVanillaServerDir(t, dir, port, dedicatedConsoleProperties(rconPort, false), files)
				var addr string
				var wait func() int
				if target == "vanilla" {
					addr, _, wait = vanillaConsoleExisting(t, jar, port, dir)
				} else {
					process := startDedicatedConsole(t, dir, port)
					addr, wait = process.addr, process.wait
				}
				if tc.want != custom {
					peer := openChatTestPeer(t, addr, profile)
					command := "execute if biome ~ -61 ~ " + tc.want
					var reply string
					for _, packet := range capturePlayCommand(t, peer, command) {
						if packet.ID == server.IDPlaySystemChatCB {
							reply = chatKey(packet.Data)
						}
					}
					if reply != "commands.execute.conditional.pass" {
						t.Errorf("%s reply = %q, want a matching biome in fresh terrain", command, reply)
					}
				}
				control := dedicatedConsoleRCON(t, rconPort)
				checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
				if code := wait(); code != 0 {
					t.Fatalf("RCON stop exited with code %d", code)
				}
				_, saved := readWorldGenerationOptions(t, path)
				if got := flatWorldGenerationSettings(saved)["biome"]; got != tc.want {
					t.Errorf("saved flat biome = %q, want %q", got, tc.want)
				}
			})
		}
	}
}

func addFlatBiomePack(t *testing.T, files map[string]string, pack string, archive bool) {
	t.Helper()
	resources := map[string]string{
		"data/parity/worldgen/biome/dry_meadow.json": `{"attributes":{"minecraft:visual/sky_color":"#314159"},"carvers":[],"downfall":0.15,"effects":{"water_color":"#377bbb"},"features":[],"has_precipitation":false,"spawn_costs":{},"spawners":{},"temperature":0.9}`,
	}
	writeBiomeTestPack(t, files, pack, archive, resources)
}

func writeBiomeTestPack(t *testing.T, files map[string]string, pack string, archive bool, resources map[string]string) {
	t.Helper()
	resources["pack.mcmeta"] = `{"pack":{"description":"flat biome control","min_format":107,"max_format":107}}`
	if !archive {
		for name, body := range resources {
			files["world/datapacks/"+pack+"/"+name] = body
		}
		return
	}
	var body bytes.Buffer
	writer := zip.NewWriter(&body)
	for name, contents := range resources {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	files["world/datapacks/"+pack+".zip"] = body.String()
}
