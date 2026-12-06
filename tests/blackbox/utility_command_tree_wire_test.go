package blackbox

import (
	"slices"
	"testing"

	"mc-go/internal/server"
)

func TestUtilityCommandTreesWireParity(t *testing.T) {
	compareCommandWireTrees(t, "UtilityTree", []string{"damage", "return", "ride", "spreadplayers", "stopwatch"})
}

func compareCommandWireTrees(t *testing.T, name string, commands []string) {
	t.Helper()
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	read := func(addr string) map[string]string {
		t.Helper()
		peer := openChatTestPeer(t, addr, name)
		for _, p := range peer.InitialPackets() {
			if p.ID != server.IDPlayCommands {
				continue
			}
			nodes, root := readBrigadierWireTree(t, p.Data)
			branches := make(map[string]string, len(commands))
			for _, child := range nodes[root].children {
				if command := nodes[child].name; slices.Contains(commands, command) {
					branches[command] = commandTreeSignature(t, nodes, []int32{child})
				}
			}
			return branches
		}
		t.Fatalf("%s missed Commands in the initial Play packets", addr)
		return nil
	}
	want, got := read(targets.vanilla), read(targets.mcgo)
	for _, command := range commands {
		t.Run(command, func(t *testing.T) {
			if want[command] == "" {
				t.Fatalf("official Commands missed %s", command)
			}
			if got[command] != want[command] {
				t.Fatalf("command branches differ\nvanilla:\n%s\nmc-go:\n%s", want[command], got[command])
			}
		})
	}
}
