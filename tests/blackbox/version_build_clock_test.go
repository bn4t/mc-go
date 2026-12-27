//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/server"
)

// Preserve the date, time and time zone as well as the order and NBT
// types of all the other fields. A missing build line must fail on its own.
func TestVersionBuildClockParity(t *testing.T) {
	const name = "VersionClock"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	var official []string
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c := openChatTestPeer(t, target.addr, name)
			defer c.Close()
			var rows []string
			var build string
			for _, p := range capturePlayCommand(t, c, "version") {
				if p.ID != server.IDPlaySystemChatCB {
					continue
				}
				line := fmt.Sprintf("%#x:%s", p.ID, p.Data)
				tree, ok := componentTree(line, true)
				if !ok {
					t.Fatalf("invalid component %x", p.Data)
				}
				rows = append(rows, tree)
				if key, args, ok := componentArgs(line); ok && key == "commands.version.build_time" {
					if len(args) != 1 || build != "" {
						t.Fatalf("version build args %#v", args)
					}
					build, _ = args[0].(string)
				}
			}
			if len(rows) != 10 || build == "" {
				t.Fatalf("version rows=%q build=%q", rows, build)
			}
			t.Logf("version build %s", build)
			if target.name == "vanilla" {
				official = rows
				return
			}
			if official != nil && !slices.Equal(official, rows) {
				t.Fatalf("version got %q want %q", rows, official)
			}
		})
	}
}
