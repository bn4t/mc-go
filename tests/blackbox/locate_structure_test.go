//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// TestLocateStructureParity pins /locate structure in a generated
// world with structures on: findNearestMapStructure's random-spread
// ring search (first hit per placement ring, nearest across
// placements), structure tags printed with the found member, the locate
// position (start chunk corner, y "~") and the floored horizontal
// distance, from several sources via execute positioned. Cover jigsaws
// and the cartographer's map tags, including non-jigsaw targets. /locate biome runs
// findClosestBiome3d: the spiral of 32-block columns, the heights out
// from the source y, the reported y and 3D distance.
func TestLocateStructureParity(t *testing.T) {
	const seed = 12345
	// The watchdog can terminate a busy vanilla process while it
	// performs this series of synchronous distant searches. Bound each
	// reply independently below, inside the process watchdog budget.
	props := map[string]string{
		"max-tick-time":                  "240000",
		"level-type":                     "minecraft:normal",
		"generator-settings":             "{}",
		"level-seed":                     fmt.Sprint(seed),
		"generate-structures":            "true",
		"view-distance":                  "2",
		"simulation-distance":            "2",
		"command-spam-threshold-seconds": "0",
	}
	files := map[string]string{"ops.json": opsJSONFor("LocateProbe")}
	tg := requireBlackboxFiles(t, props, files, func(s *server.Server) {
		s.LevelType = server.LevelTypeNormal
		s.WorldSeed = seed
		s.GenerateStructures = true
		s.ViewDistance = 2
		s.SimulationDistance = 2
	})
	defer tg.cleanup()

	var cmds []string
	for _, at := range [][2]int{{0, 0}, {1500, -2200}, {-3100, 700}} {
		for _, st := range []string{
			"minecraft:village_plains", "#minecraft:village", "minecraft:pillager_outpost",
			"minecraft:trail_ruins", "minecraft:trial_chambers", "minecraft:ancient_city",
			"minecraft:village_snowy",
		} {
			cmds = append(cmds, fmt.Sprintf("execute positioned %d 70 %d run locate structure %s", at[0], at[1], st))
		}
	}
	for _, target := range []string{
		"savanna_village", "ocean_explorer", "trial_chambers", "woodland_explorer",
		"snowy_village", "taiga_village", "desert_village", "jungle_explorer",
		"plains_village", "swamp_explorer",
	} {
		cmds = append(cmds, "execute positioned 10.5 240 0.5 run locate structure #minecraft:on_"+target+"_maps")
	}
	// A joining player lands at a random spot near spawn, so every
	// search names its source.
	cmds = append(cmds, "execute positioned 37 64 -12 run locate structure minecraft:village_desert",
		"locate structure minecraft:bastion_remnant",
		"execute positioned 300 70 -900 run locate biome minecraft:jungle",
		"execute positioned 300 70 -900 run locate biome #minecraft:is_ocean",
		"execute positioned -2000 -20 4000 run locate biome minecraft:deep_dark",
		"execute positioned 37 64 -12 run locate biome minecraft:mushroom_fields",
		"execute positioned 37 30 -12 run locate biome minecraft:lush_caves",
		"locate biome minecraft:nether_wastes",
		"locate biome #minecraft:is_nether")

	run := func(addr string) []string {
		if addr == tg.vanilla {
			defer func() {
				if t.Failed() {
					log, _ := os.ReadFile(filepath.Join(vanillaDirForDebug, "vanilla.log"))
					t.Logf("vanilla locate log: %s", tail(log, 2300))
				}
			}()
		}
		// Use a play client that confirms the initial teleport and services
		// keep-alives throughout long generated-world searches.
		c, err := conformance.OpenPlay(t.Context(), conformance.Config{Endpoint: addr, Protocol: 776, Username: "LocateProbe", Timeout: 3 * time.Minute})
		if err != nil {
			t.Fatalf("%s join: %v", addr, err)
		}
		defer c.Close()
		var out []string
		for i, cmd := range cmds {
			if err := c.Command(cmd); err != nil {
				t.Fatalf("%s case %d %q: %v", addr, i, cmd, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
			var got string
			_, err := c.WaitPacket(ctx, func(packet conformance.Packet) bool {
				if packet.ID != server.IDPlaySystemChatCB {
					return false
				}
				tree, ok := componentTree(fmt.Sprintf("%#x:%s", packet.ID, packet.Data), true)
				if !ok || !strings.Contains(tree, "commands.locate") {
					return false
				}
				got = tree
				return true
			})
			cancel()
			if err != nil {
				t.Fatalf("%s case %d %q: %v", addr, i, cmd, err)
			}
			t.Logf("%s case %d %q: %s", addr, i, cmd, got)
			out = append(out, got)
		}
		return out
	}
	want := run(tg.vanilla)
	got := run(tg.mcgo)
	for i := range cmds {
		if want[i] != got[i] {
			t.Errorf("%s:\n  vanilla %s\n  mc-go   %s", cmds[i], want[i], got[i])
		}
	}
}
