//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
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
			d.requireChestContent("cursor source", 11)
			const item = "1#3"
			if d.snap.menu[54] != item {
				t.Fatalf("initial chest hotbar %q, want %q", d.snap.menu[54], item)
			}
			d.click("lift-cursor", 54, 0, 0, false, false, 54)
			d.awaitSnapshot("cursor pickup", func(s clickSnap) bool { return s.menu[54] == "-" && s.carried == item })

			// Observe the direct return before a stale click can request a
			// snapshot. A quiet network interval cannot prove either receipt.
			var returned, resynced int
			d.observe = func(p usePkt) {
				switch p.id {
				case server.IDPlayContainerClose:
					t.Errorf("client close received an echo: %x", p.data)
				case server.IDPlaySetPlayerInventory:
					if !bytes.Equal(p.data, []byte{0, 3, 1, 0, 0}) {
						t.Fatalf("unexpected returned stack %x", p.data)
					}
					returned++
				case server.IDPlayContainerContent:
					r := protocol.NewPacketReader(p.data)
					if id, err := r.VarInt(); err == nil && id == 0 {
						resynced++
					}
				}
			}
			var wrong protocol.Buffer
			wrong.VarInt(-1)
			if err := d.pw.WritePacket(server.IDPlayCloseContainerSB, wrong.Bytes()); err != nil {
				t.Fatal(err)
			}
			d.awaitSnapshot("close-wrong-id", func(clickSnap) bool { return returned > 0 })
			if resynced != 0 {
				t.Fatal("unexpected player snapshot on close")
			}
			d.click("closed-inventory", 9, 0, 6, true, true)
			d.awaitSnapshot("window zero resync", func(clickSnap) bool { return resynced > 0 })
			if returned != 1 || resynced != 1 {
				t.Fatalf("returns %d snapshots %d, want one each", returned, resynced)
			}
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
