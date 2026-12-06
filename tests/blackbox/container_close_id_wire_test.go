//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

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

func TestForcedContainerCloseWireParity(t *testing.T) {
	const name = "ForcedMenuClose"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			d := newClickDriverOn(t, target.addr, name, "minecraft:chest", 2, nil, nil)
			var want protocol.Buffer
			want.VarInt(d.win)
			sendCommand(t, d.pw, fmt.Sprintf("setblock %d -61 0 minecraft:air", d.stationX))
			deadline := time.Now().Add(10 * time.Second)
			var closePackets [][]byte
			take := func(pkts []usePkt) {
				for _, p := range pkts {
					if p.id == server.IDPlayContainerClose {
						closePackets = append(closePackets, p.data)
					}
				}
			}
			for len(closePackets) == 0 && time.Now().Before(deadline) {
				take(d.sink.take())
				if len(closePackets) == 0 {
					time.Sleep(20 * time.Millisecond)
				}
			}
			if len(closePackets) == 0 {
				t.Fatal("removing the open chest did not send Container Close")
			}
			settleUse(t, d.sink, take, "forced-container-close")
			if len(closePackets) != 1 || !bytes.Equal(closePackets[0], want.Bytes()) {
				t.Fatalf("forced close bodies %x, want one body %x for the open window", closePackets, want.Bytes())
			}
		})
	}
}
