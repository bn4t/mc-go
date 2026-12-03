package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// TestMiscParity covers the stateless server-management commands:
// save-all/off/on, defaultgamemode, setidletimeout, seed, reload
// (which resends tags/recipes/book-settings), debug/perf/jfr
// profiling shells, trigger, random, spectate and transfer. The
// world seed, profiler timings, jfr filenames and dice rolls differ
// per run and are normalized out.
func TestMiscParity(t *testing.T) {
	// An external target supplies its own writable save location.
	var configure func(*server.Server)
	if os.Getenv(targetProp) == "" {
		path := filepath.Join(t.TempDir(), "world.json")
		configure = func(s *server.Server) { s.WorldPath = path }
	}
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, configure)
	defer targets.cleanup()

	cmds := []string{
		`summon minecraft:pig ~ ~ ~`,
		`save-all`,
		`save-all flush`,
		`save-all bogus`,
		`save-off`,
		`save-off`,
		`save-on`,
		`save-on`,
		`save-off extra`,
		`defaultgamemode`,
		`defaultgamemode survival`,
		`defaultgamemode creative`,
		`defaultgamemode bogus`,
		`defaultgamemode survival extra`,
		`setidletimeout`,
		`setidletimeout 30`,
		`setidletimeout 0`,
		`setidletimeout -1`,
		`setidletimeout x`,
		`setidletimeout 1 extra`,
		`seed`,
		`seed extra`,
		`reload`,
		`reload extra`,
		`publish`,
		`publish 25566`,
		`publish x`,
		`debug`,
		`debug stop`,
		`debug start`,
		`debug start`,
		`debug stop`,
		`debug report`,
		`perf`,
		`perf stop`,
		`perf start`,
		`perf start`,
		`perf stop`,
		`perf 10`,
		`jfr`,
		`jfr start`,
		`jfr start`,
		`jfr stop`,
		`jfr bogus`,
		`trigger`,
		`trigger score`,
		`trigger score add`,
		`trigger score add 1`,
		`trigger score bogus`,
		`random`,
		`random value`,
		`random value 1`,
		`random value 1..10`,
		`random roll 1..6`,
		`random value 10..1`,
		`random value 1..10 minecraft:overworld`,
		`random bogus`,
		`spectate`,
		`spectate @s`,
		`spectate @e[type=minecraft:pig,limit=1]`,
		`spectate nosuchplayer`,
		`transfer`,
		`transfer localhost`,
		`transfer localhost 25565`,
		`transfer localhost 25565 @s`,
		`transfer localhost 0 @s`,
		`transfer localhost 65536 @s`,
		`transfer localhost 25565 nosuchplayer`,
		`transfer localhost x @s`,
	}

	jfrRe := regexp.MustCompile(`debug/server-\d{4}-\d{2}-\d{2}-\d{6}\.jfr`)
	numRe := regexp.MustCompile(`"(-?\d+\.?\d*)"|i\(-?\d+\)`)
	seedRe := regexp.MustCompile(`"(-?\d+)"`)
	randRe := regexp.MustCompile(`i\(-?\d+\)`)
	mask := func(line string) string {
		if strings.Contains(line, "commands.seed.success") {
			return seedRe.ReplaceAllString(line, `"S"`)
		}
		if strings.Contains(line, "commands.debug.stopped") ||
			strings.Contains(line, "commands.perf.stopped") {
			return numRe.ReplaceAllString(line, `N`)
		}
		if strings.Contains(line, "commands.jfr.stopped") {
			return jfrRe.ReplaceAllString(line, `debug/server-T.jfr`)
		}
		if strings.Contains(line, "commands.random.") {
			return randRe.ReplaceAllString(line, `i(N)`)
		}
		return line
	}

	ids := server.LatestVersion().IDs
	run := func(leg, addr string) [][]string {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		c := compactSaveOpen(t, ctx, addr, 776, "P")
		defer c.Close()
		ready, cancelReady := context.WithTimeout(ctx, 30*time.Second)
		err := compactSaveFence(ready, c, "misc-ready", nil)
		cancelReady()
		if err != nil {
			t.Fatalf("%s command-stream readiness: %v", leg, err)
		}
		out := make([][]string, 0, len(cmds))
		for i, cmd := range cmds {
			t.Logf("%s send %d %q", leg, i, cmd)
			if err := c.Command(cmd); err != nil {
				t.Fatalf("%s command %q: %v", leg, cmd, err)
			}
			var evs, reloadPackets []string
			seenReload := make(map[int32]bool)
			replies := make(map[string]bool)
			observe := func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlaySystemChatCB:
					line := fmt.Sprintf("%#x:%s", p.ID, p.Data)
					if key, _, ok := componentArgs(line); ok {
						if key == "commands.perf.reportSaved" {
							return
						}
						replies[key] = true
					}
					if tree, ok := componentTree(line, true); ok {
						evs = append(evs, "chat "+maskUUID(mask(tree)))
					}
				case ids.PlayUpdateTags, ids.PlayUpdateRecipes, server.IDPlayRecipeBookSet:
					// Reload sends these bodies after resource application.
					// Registry entry order varies across runs. Compare the
					// packet sequence, IDs and lengths.
					seenReload[p.ID] = true
					reloadPackets = append(reloadPackets, fmt.Sprintf("pkt %#x: len %d", p.ID, len(p.Data)))
				case ids.PlayTransfer, ids.PlaySetCamera:
					evs = append(evs, fmt.Sprintf("pkt %#x: len %d", p.ID, len(p.Data)))
				}
			}
			complete := func() bool {
				switch cmd {
				case "reload":
					return replies["commands.reload.success"] && len(seenReload) == 3
				case "perf stop":
					return replies["commands.perf.stopped"] || replies["commands.perf.notRunning"]
				default:
					return true
				}
			}
			commandCtx, cancelCommand := context.WithTimeout(ctx, 30*time.Second)
			if !complete() {
				_, err := c.WaitPacket(commandCtx, func(p conformance.Packet) bool {
					observe(p)
					return complete()
				})
				if err != nil {
					cancelCommand()
					t.Fatalf("%s %q completion: %v (replies %v, reload packets %v)", leg, cmd, err, evs, reloadPackets)
				}
			}
			if err := compactSaveFence(commandCtx, c, "misc-command-"+strconv.Itoa(i), observe); err != nil {
				cancelCommand()
				t.Fatalf("%s %q command receipt: %v", leg, cmd, err)
			}
			if cmd == "perf start" && replies["commands.perf.started"] {
				// Java installs the metrics recorder on a subsequent server
				// tick. Observe a live time update after the activation reply.
				if _, err := c.WaitPacket(commandCtx, func(p conformance.Packet) bool {
					observe(p)
					return p.ID == server.IDPlayUpdateTime
				}); err != nil {
					cancelCommand()
					t.Fatalf("%s %q activation tick: %v", leg, cmd, err)
				}
			}
			cancelCommand()
			out = append(out, append(evs, reloadPackets...))
		}
		return out
	}

	want := run("vanilla", targets.vanilla)
	got := run("mc-go", targets.mcgo)
	for i, cmd := range cmds {
		if len(want[i]) != len(got[i]) {
			t.Errorf("cmd %q: vanilla %v\n  mc-go %v", cmd, want[i], got[i])
			continue
		}
		for j := range want[i] {
			if want[i][j] != got[i][j] {
				t.Errorf("cmd %q event %d:\n  vanilla %s\n  mc-go   %s", cmd, j, want[i][j], got[i][j])
			}
		}
	}
}
