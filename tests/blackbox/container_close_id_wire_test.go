//go:build blackbox

package blackbox

import (
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestContainerCloseWindowIDParity(t *testing.T) {
	const name = "CloseWrongID"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			d := newClickDriverOn(t, target.addr, name, "minecraft:chest", 2, [][2]string{{"hotbar.0", "minecraft:stone 3"}}, nil)
			d.click("lift-cursor", 54, 0, 0, false, false)
			item := d.snap.carried
			if !strings.HasSuffix(item, "#3") {
				t.Fatalf("menu cursor did not pick up the three-item stack: %q", item)
			}
			var wrong protocol.Buffer
			wrong.VarInt(-1)
			if err := d.pw.WritePacket(server.IDPlayCloseContainerSB, wrong.Bytes()); err != nil {
				t.Fatal(err)
			}
			settleUse(t, d.sink, func(pkts []usePkt) {
				d.foldPkts(pkts)
				for _, p := range pkts {
					if p.id == server.IDPlayContainerClose {
						t.Errorf("client close received an echo: %x", p.data)
					}
				}
			}, "close-wrong-id")
			d.click("closed-inventory", 9, 0, 6, true, true)
			if got := d.snap.p0[36]; got != item || d.snap.carried != "-" {
				t.Fatalf("window close left hotbar %q and cursor %q, want %q and empty", got, d.snap.carried, item)
			}
		})
	}
}
