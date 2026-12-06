package blackbox

import (
	"testing"

	"mc-go/internal/server"
)

func TestBlockRegionCommandTreesWireParity(t *testing.T) {
	const name = "BlockRegionTree"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	read := func(addr string) string {
		t.Helper()
		peer := openChatTestPeer(t, addr, name)
		for _, p := range peer.InitialPackets() {
			if p.ID != server.IDPlayCommands {
				continue
			}
			nodes, root := readBrigadierWireTree(t, p.Data)
			indexes := make(map[string]int32, len(nodes[root].children))
			for _, child := range nodes[root].children {
				indexes[nodes[child].name] = child
			}
			var branches []int32
			for _, command := range []string{"clone", "fill", "fillbiome", "forceload"} {
				index, ok := indexes[command]
				if !ok {
					t.Fatalf("%s missed %s in Commands", addr, command)
				}
				branches = append(branches, index)
			}
			return commandTreeSignature(t, nodes, branches)
		}
		t.Fatalf("%s missed Commands in the initial Play packets", addr)
		return ""
	}
	want, got := read(targets.vanilla), read(targets.mcgo)
	if got != want {
		t.Fatalf("block-region command branches differ\nvanilla:\n%s\nmc-go:\n%s", want, got)
	}
}
