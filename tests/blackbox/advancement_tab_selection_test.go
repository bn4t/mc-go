//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPackAdvancementTabSelectionParity(t *testing.T) {
	const name = "SelectTab"
	const observer = "WatchTab"
	directory := t.TempDir()
	files := map[string]string{"ops.json": opsJSONFor(name, observer)}
	put := func(path, body string) {
		rel := "datapacks/tabs/" + path
		files["world/"+rel] = body
		local := filepath.Join(directory, rel)
		if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(local, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put("pack.mcmeta", `{"pack":{"description":"advancement selection","min_format":107,"max_format":107}}`)
	for _, def := range []struct {
		id, parent      string
		display, hidden bool
	}{
		{"oracle:blank", "", false, false},
		{"oracle:visible", "", true, false},
		{"oracle:secret", "", true, true},
		{"oracle:child", "oracle:visible", true, false},
		{"oracle:orphan", "oracle:missing", true, false},
		{"minecraft:story/root", "", false, false},
		{"minecraft:story/mine_stone", "", true, false},
		{"minecraft:adventure/root", "oracle:visible", true, false},
	} {
		body := `{"criteria":{"manual":{"trigger":"minecraft:impossible"}}`
		if def.parent != "" {
			body += fmt.Sprintf(`,"parent":%q`, def.parent)
		}
		if def.display {
			body += fmt.Sprintf(`,"display":{"title":"Root","description":"Select","icon":{"id":"minecraft:paper"},"hidden":%t}`, def.hidden)
		}
		ns, id, _ := strings.Cut(def.id, ":")
		put("data/"+ns+"/advancement/"+id+".json", body+"}")
	}
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, files, func(s *server.Server) { s.WorldDir = directory; s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			p := openChatTestPeer(t, target.addr, name)
			q := openChatTestPeer(t, target.addr, observer)
			ids := server.LatestVersion().IDs
			// Empty input closes the screen. A dash means silence, while
			// "clear" requires the single-byte empty optional.
			for i, step := range []struct{ input, want string }{
				{"oracle:blank", "-"},
				{"oracle:missing", "-"},
				{"oracle:visible", "oracle:visible"},
				{"oracle:visible", "-"},
				{"", "-"},
				{"oracle:visible", "-"},
				{"oracle:missing", "-"},
				{"oracle:visible", "-"},
				{"oracle:child", "clear"},
				{"oracle:child", "-"},
				{"oracle:secret", "oracle:secret"},
				{"oracle:orphan", "clear"},
				{"oracle:visible", "oracle:visible"},
				{"oracle:blank", "clear"},
				{"nether/root", "minecraft:nether/root"},
				{"story/root", "clear"},
				{"story/mine_stone", "minecraft:story/mine_stone"},
				{":story/mine_stone", "-"},
				{"adventure/root", "clear"},
				{"husbandry/root", "minecraft:husbandry/root"},
				{"bad:root", "-"},
				{"end/root", "minecraft:end/root"},
				{"recipes/root", "clear"},
				{"oracle:visible", "oracle:visible"},
				{"", "-"},
				{"oracle:visible", "-"},
				{"story/root", "clear"},
			} {
				var req, want protocol.Buffer
				if step.input == "" {
					req.VarInt(1)
				} else {
					req.VarInt(0)
					req.String(step.input)
				}
				switch step.want {
				case "-":
				case "clear":
					want.Bool(false)
				default:
					want.Bool(true)
					want.String(step.want)
				}
				sendChatWirePacket(t, p, server.IDPlaySeenAdvancementsSB, req.Bytes())
				tx := int32(5000 + i)
				requestEntityDataBB(t, p, tx, p.EntityID)
				replies := 0
				readEntityDataBB(t, ctx, p, tx, func(packet conformance.Packet) {
					if packet.ID == ids.PlaySelectAdvancementsTab {
						replies++
						if step.want == "-" || replies != 1 || !bytes.Equal(packet.Data, want.Bytes()) {
							t.Fatalf("step %d input %q reply %d body %x want %q (%x)", i, step.input, replies, packet.Data, step.want, want.Bytes())
						}
					}
				})
				if step.want != "-" && replies == 0 {
					t.Fatalf("step %d input %q missed %q", i, step.input, step.want)
				}
			}
			requestEntityDataBB(t, q, 100, q.EntityID)
			readEntityDataBB(t, ctx, q, 100, func(packet conformance.Packet) {
				if packet.ID == ids.PlaySelectAdvancementsTab {
					t.Fatalf("observer got tab %x", packet.Data)
				}
			})
		})
	}
}
