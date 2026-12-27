//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// Keep empty replies as well as every literal usage line and styled
// parse failure. The following list reply closes the command window.
func TestHelpTopicPermissionsParity(t *testing.T) {
	roles := []struct {
		name     string
		level    int
		commands []string
	}{
		{"GuideZero", 0, []string{
			"help time",
			"help random",
			"help help",
			"help list",
		}},
		{"GuideOne", 1, []string{
			"help trigger",
			"help random value",
			"help seed",
			"help me",
		}},
		{"GuideTwo", 2, []string{
			"help time query",
			"help random reset",
			"help datapack",
			"help weather",
			"help teleport",
			"help seed",
			"help tp",
			"help ban",
			"help kick",
			"help whitelist",
			"help version",
			"help tick",
			"help execute",
			"help datapack create",
			"help xp",
		}},
		{"GuideThree", 3, []string{
			"help tick",
			"help random",
			"help ban",
			"help kick",
			"help datapack",
			"help datapack create",
			"help save-all",
			"help stop",
			"help perf",
			"help jfr",
			"help transfer",
			"help whitelist",
			"help gamemode",
			"help op",
			"help pardon",
		}},
		{"GuideFour", 4, playerHelpTopics()},
	}
	var ops []string
	for _, role := range roles {
		if role.level == 0 {
			continue
		}
		ops = append(ops, fmt.Sprintf(`{"uuid":"%s","name":"%s","level":%d,"bypassesPlayerLimit":false}`, server.DashUUID(server.OfflineUUID(role.name)), role.name, role.level))
	}
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": "[" + strings.Join(ops, ",") + "]"}, func(s *server.Server) {
		s.OpsRequired = true
		for _, role := range roles {
			if role.level > 0 {
				s.SetOpLevel(role.name, role.level)
			}
		}
	})
	defer tg.cleanup()
	var official []string
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			var rows []string
			for _, role := range roles {
				peer := openChatTestPeer(t, target.addr, role.name)
				capturePlayCommand(t, peer, "help nowhere")
				for _, command := range role.commands {
					var replies []string
					for _, packet := range capturePlayCommand(t, peer, command) {
						if packet.ID != server.IDPlaySystemChatCB {
							continue
						}
						r := bytes.NewReader(packet.Data)
						value, err := nbt.ReadUnnamed(r)
						overlay, tail := r.ReadByte()
						if err != nil || tail != nil || overlay != 0 || r.Len() != 0 {
							t.Fatalf("%s %s bad chat %x", role.name, command, packet.Data)
						}
						replies = append(replies, renderNBT(value, true))
					}
					row := fmt.Sprintf("%d %s | %v", role.level, command, replies)
					if official != nil && row != official[len(rows)] {
						t.Errorf("row %d got %s, want %s", len(rows), row, official[len(rows)])
					}
					rows = append(rows, row)
				}
				_ = peer.Close()
			}
			if len(rows) != 216 {
				t.Fatalf("expected 216 commands, got %d", len(rows))
			}
			checkHiveRows(t, "Help permissions", rows, "d8eeabcb15d5a789adcaa64c89af19bbb6edbe13a4ced4463f96cbec55b12238")
			official = rows
		})
	}
}
