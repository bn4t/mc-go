package blackbox

import (
	"encoding/json"
	"slices"
	"testing"

	"mc-go/internal/server"
)

func TestCommandRootPermissionsWireParity(t *testing.T) {
	names := []string{"TreeVisitor", "TreeOpOne", "TreeOpTwo", "TreeOpThree", "TreeOpFour"}
	type operator struct {
		UUID              string `json:"uuid"`
		Name              string `json:"name"`
		Level             int    `json:"level"`
		BypassesPlayerCap bool   `json:"bypassesPlayerLimit"`
	}
	var entries []operator
	for level, name := range names {
		if level > 0 {
			entries = append(entries, operator{UUID: server.DashUUID(server.OfflineUUID(name)), Name: name, Level: level})
		}
	}
	ops, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": string(ops)}, func(s *server.Server) {
		s.OpsRequired = true
		for _, entry := range entries {
			s.SetOpLevel(entry.Name, entry.Level)
		}
	})
	defer targets.cleanup()
	read := func(t *testing.T, addr, name string) []string {
		t.Helper()
		peer := openChatTestPeer(t, addr, name)
		defer peer.Close()
		for _, p := range peer.InitialPackets() {
			if p.ID != server.IDPlayCommands {
				continue
			}
			nodes, root := readBrigadierWireTree(t, p.Data)
			roots := make([]string, 0, len(nodes[root].children))
			for _, child := range nodes[root].children {
				roots = append(roots, nodes[child].name)
			}
			return roots
		}
		t.Fatalf("%s missed Commands", name)
		return nil
	}
	stock := read(t, targets.vanilla, names[4])
	if len(stock) == 0 {
		t.Fatal("empty stock operator command root list")
	}
	for level, name := range names {
		want := stock
		if level < 4 {
			want = read(t, targets.vanilla, name)
		}
		got := read(t, targets.mcgo, name)
		for _, root := range stock {
			wantVisible, gotVisible := slices.Contains(want, root), slices.Contains(got, root)
			if wantVisible != gotVisible {
				t.Errorf("permission level %d root %s visibility: vanilla %t, mc-go %t", level, root, wantVisible, gotVisible)
			}
		}
		t.Logf("permission level %d exposes %d stock roots", level, len(want))
	}
}
