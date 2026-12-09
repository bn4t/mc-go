//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestDedicatedRCONBiomePredicateParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			preset := world.DefaultFlatPreset()
			preset.Biome = "parity:dry_meadow"
			if err := world.WriteLevel(world.LevelData{Dir: filepath.Join(dir, "world"), LevelName: "world",
				Generator: "flat", Flat: preset, Seed: 72, Spawn: [3]int{8, -60, 8}}); err != nil {
				t.Fatal(err)
			}
			files := make(map[string]string)
			addFlatBiomePack(t, files, "biome_pin", false)
			writeBiomeTestPack(t, files, "z_tags", true, map[string]string{
				"data/parity/tags/worldgen/biome/meadow.json":       `{"values":["parity:dry_meadow","minecraft:plains"]}`,
				"data/parity/tags/worldgen/biome/empty.json":        `{"values":[]}`,
				"data/minecraft/tags/worldgen/biome/is_forest.json": `{"replace":true,"values":["parity:dry_meadow"]}`,
			})
			writeVanillaServerDir(t, dir, port, dedicatedConsoleProperties(rconPort, false), files)
			var wait func() int
			if target == "vanilla" {
				_, _, wait = vanillaConsoleExisting(t, jar, port, dir)
			} else {
				wait = startDedicatedConsole(t, dir, port).wait
			}
			control := dedicatedConsoleRCON(t, rconPort)
			rconSend(t, control, 79, 2, "forceload add 8 8")
			if id, kind, text := rconPkt(t, control); id != 79 || kind != 0 {
				t.Fatalf("forceload reply id=%d type=%d text=%q", id, kind, text)
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				rconSend(t, control, 80, 2, "execute if loaded 8 -60 8")
				id, kind, text := rconPkt(t, control)
				if id != 80 || kind != 0 {
					t.Fatalf("chunk readiness reply id=%d type=%d text=%q", id, kind, text)
				}
				if text == "Test passed" {
					break
				}
				if text != "Test failed" || time.Now().After(deadline) {
					t.Fatalf("forced biome column never became loaded, reply %q", text)
				}
				time.Sleep(100 * time.Millisecond)
			}
			for i, tc := range []struct{ command, want string }{
				{"execute if biome 8 -60 8 parity:dry_meadow", "Test passed"},
				{"execute if biome 8 -60 8 #parity:meadow", "Test passed"},
				{"execute if biome 8 -60 8 #is_forest", "Test passed"},
				{"execute if biome 8 -60 8 #:is_forest", "Test passed"},
				{"execute if biome 8 -60 8 #parity:empty", "Test failed"},
				{"execute unless biome 8 -60 8 #parity:empty", "Test passed"},
				{"execute if biome 8 -60 8 parity:not_a_biome", "Can't find element 'parity:not_a_biome' of type 'minecraft:worldgen/biome'...ot_a_biome<--[HERE]"},
				{"execute if biome 8 -60 8 #parity:missing run list", "Can't find tag 'parity:missing' of type 'minecraft:worldgen/biome'...ty:missing run list<--[HERE]"},
				{"execute if biome 8 -60 8 #parity:meadow! run list", "Expected whitespace to end one argument, but found trailing data...ity:meadow! run list<--[HERE]"},
				{"execute if biome 4096 -60 4096 #parity:missing", "Can't find tag 'parity:missing' of type 'minecraft:worldgen/biome'...ty:missing<--[HERE]"},
				{"execute if biome 4096 -60 4096 #parity:meadow", "That position is not loaded"},
				{"execute if biome 4096 -60 4096 #parity:meadow run list", ""},
				{"execute if biome 8 -200 8 #parity:meadow", "That position is out of this world!"},
				{"execute if biome 8 -60 8 #parity:meadow run list", "There are 0 of a max of 2 players online: "},
			} {
				checkRCONIPv4Reply(t, control, 90+int32(i), tc.command, tc.want)
			}
			checkRCONIPv4Reply(t, control, 200, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
		})
	}
}
