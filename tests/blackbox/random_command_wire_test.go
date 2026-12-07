//go:build blackbox

package blackbox

import (
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestRandomCommandWireParity(t *testing.T) {
	const op, regular = "RandomOp", "RandomRegular"
	const drawTree = `random 01 -1
 value 01 -1
  range 06 39
 roll 01 -1
  range 06 39`
	const opTree = `random 01 -1
 value 01 -1
  range 06 39
   sequence 36 36  minecraft:ask_server
 roll 01 -1
  range 06 39
   sequence 36 36  minecraft:ask_server
 reset 21 -1
  * 05 -1
   seed 06 3 00
    includeWorldSeed 06 0
     includeSequenceId 06 0
  sequence 16 36  minecraft:ask_server
   seed 06 3 00
    includeWorldSeed 06 0
     includeSequenceId 06 0`
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(op, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			admin := openChatTestPeer(t, target.addr, op)
			defer admin.Close()
			player := openChatTestPeer(t, target.addr, regular)
			defer player.Close()
			t.Run("command-trees", func(t *testing.T) {
				if got := randomTreeSignature(t, admin); got != opTree {
					t.Errorf("operator random command tree:\n%s\nwant:\n%s", got, opTree)
				}
				if got := randomTreeSignature(t, player); got != drawTree {
					t.Errorf("regular player random command tree:\n%s\nwant:\n%s", got, drawTree)
				}
			})
			t.Run("suggestions", func(t *testing.T) {
				for _, id := range []string{"minecraft:trial_sequence", "wire:alpha", "wire:beta"} {
					checkRandomSequenceCommand(t, admin, "random reset "+id, "commands.random.reset.success", id)
				}
				all := []string{"minecraft:trial_sequence", "wire:alpha", "wire:beta"}
				for i, probe := range []struct {
					peer    *conformance.PlayClient
					query   string
					matches []string
				}{
					{admin, "/random ", []string{"reset", "roll", "value"}},
					{player, "/random ", []string{"reset", "roll", "value"}},
					{admin, "/random va", []string{"value"}},
					{admin, "/random value ", nil},
					{admin, "/random value 1..10 ", all},
					{player, "/random value 1..10 ", all},
					{admin, "/random value 1..10 seq", all[:1]},
					{admin, "/random roll -3..8 wire:a", all[1:2]},
					{admin, "/random value ..-1 ", all},
					{admin, "/random value 1 ", all},
					{admin, "/random value 1.1..10 ", nil},
					{admin, "/random value 10..1 ", nil},
					{admin, "/random value 1..10  wire:", nil},
					{admin, "/random value 1..10 wire:alpha ", nil},
					{admin, "/random reset ", []string{"*", "minecraft:trial_sequence", "wire:alpha", "wire:beta"}},
					{player, "/random reset ", nil},
					{admin, "/random reset a", nil},
					{admin, "/random reset *", nil},
					{admin, "/random reset * ", nil},
					{admin, "/random reset * 12 ", []string{"false", "true"}},
					{admin, "/random reset * 12 f", []string{"false"}},
					{admin, "/random reset wire:alpha 12 false ", []string{"false", "true"}},
					{admin, "/random reset wire:alpha 12 false false ", nil},
				} {
					var start, length int32
					if len(probe.matches) != 0 {
						start = int32(strings.LastIndexByte(probe.query, ' ') + 1)
						length = int32(len(probe.query)) - start
					}
					assertPlainCommandSuggestion(t, probe.peer, int32(i+1), probe.query, start, length, probe.matches...)
				}
				checkRandomSequenceCommand(t, admin, "random reset *", "commands.random.reset.all.success", int32(3))
				assertPlainCommandSuggestion(t, admin, 51, "/random value 1..10 ", 0, 0)
				assertPlainCommandSuggestion(t, admin, 52, "/random reset ", 14, 0, "*")
			})
		})
	}
}

func randomTreeSignature(t *testing.T, peer *conformance.PlayClient) string {
	t.Helper()
	for _, p := range peer.InitialPackets() {
		if p.ID != server.IDPlayCommands {
			continue
		}
		nodes, root := readBrigadierWireTree(t, p.Data)
		for _, child := range nodes[root].children {
			if nodes[child].name == "random" {
				signature := commandTreeSignature(t, nodes, []int32{child})
				lines := strings.Split(strings.TrimSuffix(signature, "\n"), "\n")
				for i, line := range lines {
					lines[i] = strings.TrimRight(line, " ")
				}
				return strings.Join(lines, "\n")
			}
		}
	}
	t.Fatal("initial Commands lacks random")
	return ""
}
