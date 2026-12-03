//go:build blackbox

package blackbox

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestLiveHardcoreDifficultyCommandParity(t *testing.T) {
	for _, row := range []struct {
		name       string
		hardcore   bool
		easy, last byte
		query      string
	}{
		{"hardcore", true, server.DifficultyHard, server.DifficultyHard, "hard"},
		{"ordinary", false, server.DifficultyEasy, server.DifficultyPeaceful, "peaceful"},
	} {
		t.Run(row.name, func(t *testing.T) {
			hardcore := strconv.FormatBool(row.hardcore)
			files := map[string]string{"ops.json": opsJSONFor("DifficultyOp")}
			goProps := blackboxProperties(t, "difficulty=hard\nhardcore="+hardcore+"\n"+
				"gamemode=creative\nview-distance=2\nsimulation-distance=2\nnetwork-compression-threshold=-1\n")
			targets := requireBlackboxFiles(t, map[string]string{
				"difficulty": "hard", "hardcore": hardcore, "gamemode": "creative",
				"view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
			}, files, func(s *server.Server) {
				goProps(s)
				s.OpsRequired = true
				s.SetOpLevel("DifficultyOp", 4)
			})
			defer targets.cleanup()
			for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(endpoint.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
					defer cancel()
					op := compactSaveOpen(t, ctx, endpoint.addr, 776, "DifficultyOp")
					watcher := compactSaveOpen(t, ctx, endpoint.addr, 776, "DifficultyPeer")
					checkJoinDifficultyLock(t, op, 0)
					checkJoinDifficultyLock(t, watcher, 0)
					steps := []struct {
						name, command, replyKey, replyDifficulty string
						update                                   []byte
					}{
						{name: "set easy", command: "difficulty easy", replyKey: "success", replyDifficulty: "easy", update: []byte{row.easy, 0}},
						{name: "set peaceful", command: "difficulty peaceful", replyKey: "success", replyDifficulty: "peaceful", update: []byte{row.last, 0}},
						{name: "state query", command: "difficulty", replyKey: "query", replyDifficulty: row.query},
					}
					for i, step := range steps {
						if err := op.Command(step.command); err != nil {
							t.Fatal(err)
						}
						marker := "DIFFICULTY_PHASE_" + strconv.Itoa(i)
						if err := op.Command("say " + marker); err != nil {
							t.Fatal(err)
						}
						checkLiveDifficultyFence(t, op, step.name, marker, step.update, step.replyKey, step.replyDifficulty)
						checkLiveDifficultyFence(t, watcher, step.name, marker, step.update, "", "")
					}
				})
			}
		})
	}
}

func checkLiveDifficultyFence(t *testing.T, client *conformance.PlayClient, phase, marker string, update []byte, replyKey, replyDifficulty string) {
	t.Helper()
	var updates [][]byte
	var replies []map[string]any
	mixedWait(t, client, func(packet conformance.Packet) bool {
		switch packet.ID {
		case server.LatestVersion().IDs.PlayDisguisedChat:
			return structureSaidBB([]string{"0x21:" + string(packet.Data)}, marker)
		case server.IDPlayDifficulty:
			updates = append(updates, packet.Data)
		case server.IDPlaySystemChatCB:
			component, err := compactSaveComponent(packet)
			if err != nil {
				t.Fatal(err)
			}
			if key, ok := component["translate"].(string); ok && strings.HasPrefix(key, "commands.difficulty.") {
				replies = append(replies, component)
			}
		}
		return false
	})
	var wantUpdates [][]byte
	if update != nil {
		wantUpdates = [][]byte{update}
	}
	if !reflect.DeepEqual(updates, wantUpdates) {
		t.Errorf("%s %s Difficulty updates = %x, want %x", phase, client.Username(), updates, wantUpdates)
	}
	if replyKey == "" {
		if len(replies) != 0 {
			t.Errorf("%s %s received direct replies %#v", phase, client.Username(), replies)
		}
	} else {
		wantArgs := []any{map[string]any{"translate": "options.difficulty." + replyDifficulty}}
		if len(replies) != 1 || replies[0]["translate"] != "commands.difficulty."+replyKey || !reflect.DeepEqual(nbtArgs(replies[0]), wantArgs) {
			t.Errorf("%s %s replies = %#v, want commands.difficulty.%s with %#v", phase, client.Username(), replies, replyKey, wantArgs)
		}
	}
	t.Logf("%s %s received %s after Difficulty %x, replies %#v", phase, client.Username(), marker, updates, replies)
}
