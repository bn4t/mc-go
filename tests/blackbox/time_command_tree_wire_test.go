package blackbox

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestTimeCommandTreeWireParity(t *testing.T) {
	const operator, visitor = "ClockTreeOp", "ClockTreeVisitor"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(operator)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(operator, 4)
	})
	defer targets.cleanup()
	read := func(addr, name string) string {
		t.Helper()
		peer := openChatTestPeer(t, addr, name)
		defer peer.Close()
		for _, p := range peer.InitialPackets() {
			if p.ID == server.IDPlayCommands {
				return timeTreeSignature(t, p.Data)
			}
		}
		t.Fatalf("%s missed Commands in the initial Play packets", name)
		return ""
	}
	want := read(targets.vanilla, operator)
	got := read(targets.mcgo, operator)
	if want == "" || got != want {
		t.Fatalf("operator time subtree differs\nvanilla:\n%s\nmc-go:\n%s", want, got)
	}
	for _, addr := range []string{targets.vanilla, targets.mcgo} {
		if tree := read(addr, visitor); tree != "" {
			t.Fatalf("nonoperator received the time subtree:\n%s", tree)
		}
	}
}

type brigadierWireNode struct {
	flags      byte
	name       string
	children   []int32
	redirect   int32
	parser     int32
	properties []byte
	suggestion string
}

func timeTreeSignature(t *testing.T, body []byte) string {
	t.Helper()
	nodes, root := readBrigadierWireTree(t, body)
	for _, child := range nodes[root].children {
		if nodes[child].name == "time" {
			return commandTreeSignature(t, nodes, []int32{child})
		}
	}
	return ""
}

func TestOrdinaryCommandTreeWireParity(t *testing.T) {
	const name = "TreeVisitor"
	targets := requireBlackboxFiles(t, nil, nil, func(s *server.Server) { s.OpsRequired = true })
	defer targets.cleanup()
	read := func(addr string) string {
		t.Helper()
		peer := openChatTestPeer(t, addr, name)
		for _, p := range peer.InitialPackets() {
			if p.ID == server.IDPlayCommands {
				nodes, root := readBrigadierWireTree(t, p.Data)
				if len(nodes) != 26 {
					t.Fatalf("%s ordinary command tree contains %d nodes, want 26", addr, len(nodes))
				}
				children := nodes[root].children
				sort.Slice(children, func(i, j int) bool { return nodes[children[i]].name < nodes[children[j]].name })
				return commandTreeSignature(t, nodes, children)
			}
		}
		t.Fatalf("%s missed Commands in the initial Play packets", addr)
		return ""
	}
	want, got := read(targets.vanilla), read(targets.mcgo)
	if got != want {
		t.Fatalf("ordinary command tree differs\nvanilla:\n%s\nmc-go:\n%s", want, got)
	}
}

func TestOperatorCommandTreesWireParity(t *testing.T) {
	const name = "OperatorTree"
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
			indexes := make(map[string]int32)
			for _, child := range nodes[root].children {
				indexes[nodes[child].name] = child
			}
			var roots []int32
			for _, name := range []string{
				"advancement", "attribute", "ban", "ban-ip", "banlist", "bossbar", "clear", "datapack", "defaultgamemode", "deop", "dialog",
				"difficulty", "effect", "enchant", "experience", "function", "gamemode", "gamerule", "give", "jfr", "kick", "kill", "locate", "op", "pardon", "pardon-ip", "particle", "perf", "playsound",
				"recipe", "reload", "rotate", "save-all", "save-off", "save-on", "schedule", "scoreboard", "seed", "setblock", "setidletimeout", "setworldspawn", "spawnpoint",
				"spectate", "stop", "stopsound", "summon", "swing", "tag", "team", "teleport", "tick", "title", "tp", "transfer",
				"weather", "whitelist", "worldborder", "xp",
			} {
				i, ok := indexes[name]
				if !ok {
					t.Fatalf("%s missed operator command %s", addr, name)
				}
				if name == "gamerule" {
					// Vanilla enumerates rules from an identity-keyed hash map.
					children := nodes[i].children
					if len(children) != 116 {
						t.Fatalf("%s gamerule has %d branches, want 116", addr, len(children))
					}
					sort.Slice(children, func(i, j int) bool { return nodes[children[i]].name < nodes[children[j]].name })
				}
				roots = append(roots, i)
			}
			return commandTreeSignature(t, nodes, roots)
		}
		t.Fatalf("%s missed Commands in the initial Play packets", addr)
		return ""
	}
	want, got := read(targets.vanilla), read(targets.mcgo)
	if got != want {
		t.Fatalf("operator command branches differ\nvanilla:\n%s\nmc-go:\n%s", want, got)
	}
}

func readBrigadierWireTree(t *testing.T, body []byte) ([]brigadierWireNode, int32) {
	t.Helper()
	r := protocol.NewPacketReader(body)
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("decode Commands at byte %d: %v", len(body)-r.Remaining(), err)
		}
	}
	varInt := func() int32 {
		n, err := r.VarInt()
		require(err)
		return n
	}
	count := varInt()
	if count <= 0 || count > 10_000 {
		t.Fatalf("invalid Commands node count %d", count)
	}
	nodes := make([]brigadierWireNode, count)
	for i := range nodes {
		n := &nodes[i]
		var err error
		n.flags, err = r.Byte()
		require(err)
		n.redirect, n.parser = -1, -1
		children := varInt()
		if children < 0 || children > count {
			t.Fatalf("invalid child count %d at node %d", children, i)
		}
		for range children {
			child := varInt()
			if child < 0 || child >= count {
				t.Fatalf("invalid child index %d at node %d", child, i)
			}
			n.children = append(n.children, child)
		}
		if n.flags&0x08 != 0 {
			n.redirect = varInt()
			if n.redirect < 0 || n.redirect >= count {
				t.Fatalf("invalid redirect index %d at node %d", n.redirect, i)
			}
		}
		switch n.flags & 3 {
		case 0:
		case 1, 2:
			n.name, err = r.String()
			require(err)
		default:
			t.Fatalf("invalid command node type %#x", n.flags)
		}
		if n.flags&3 != 2 {
			continue
		}
		n.parser = varInt()
		start := len(body) - r.Remaining()
		switch n.parser {
		case 1, 2, 3, 4: // Brigadier float, double, integer and long
			width := 4
			if n.parser == 2 || n.parser == 4 {
				width = 8
			}
			bounds, err := r.Byte()
			require(err)
			for _, bit := range []byte{1, 2} {
				if bounds&bit != 0 {
					_, err := r.Read(width)
					require(err)
				}
			}
		case 5: // Brigadier string mode
			varInt()
		case 6, 31: // entity selector and score holder flags
			_, err := r.Byte()
			require(err)
		case 43: // minimum time
			_, err := r.Int()
			require(err)
		case 44, 45, 46, 47, 48: // registry arguments
			_, err := r.String()
			require(err)
		}
		n.properties = body[start : len(body)-r.Remaining()]
		if n.flags&0x10 != 0 {
			n.suggestion, err = r.String()
			require(err)
		}
	}
	root := varInt()
	if root < 0 || root >= count || nodes[root].flags != 0 || r.Remaining() != 0 {
		t.Fatalf("invalid Commands root %d or trailing bytes %d", root, r.Remaining())
	}
	return nodes, root
}

func commandTreeSignature(t *testing.T, nodes []brigadierWireNode, roots []int32) string {
	t.Helper()
	var result strings.Builder
	var walk func(int32, int)
	walk = func(index int32, depth int) {
		n := nodes[index]
		if depth > 12 {
			t.Fatalf("unexpected command-tree cycle at %s", n.name)
		}
		var redirect string
		if n.redirect >= 0 {
			redirect = nodes[n.redirect].name
		}
		fmt.Fprintf(&result, "%s%s %02x %d %x %s %s\n", strings.Repeat(" ", depth), n.name, n.flags, n.parser, n.properties, n.suggestion, redirect)
		for _, child := range n.children {
			walk(child, depth+1)
		}
	}
	for _, child := range roots {
		walk(child, 0)
	}
	return result.String()
}
