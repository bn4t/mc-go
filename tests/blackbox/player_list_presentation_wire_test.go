package blackbox

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerListPresentationWireParity(t *testing.T) {
	const name, label = "Presenter", "Visitor 🌎"
	uuid := server.OfflineUUID(name)
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	var changed, reset protocol.Buffer
	for _, body := range []*protocol.Buffer{&changed, &reset} {
		body.Byte(0x68)
		body.VarInt(1)
		body.UUID(uuid)
	}
	labelNBT := []byte("\x08\x00\x0eVisitor \xed\xa0\xbc\xed\xbc\x8e")
	changed.Raw([]byte{0, 1})
	changed.Raw(labelNBT)
	changed.VarInt(42)
	reset.Raw([]byte{1, 0, 0})
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			assertPacket := func(p *conformance.PlayClient, want []byte) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
				defer cancel()
				got, err := p.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlayPlayerInfoUpdate && bytes.HasPrefix(p.Data, want[:18])
				})
				if err != nil || !bytes.Equal(got.Data, want) {
					t.Fatalf("%s Player Info update %x, want %x: %v", p.Username(), got.Data, want, err)
				}
			}
			if target.name == "vanilla" {
				invokeNativePacket(t, debugPort, "player-presentation", server.DashUUID(uuid))
				assertPacket(peer, changed.Bytes())
				assertPacket(peer, reset.Bytes())
				return
			}
			observer := openChatTestPeer(t, target.addr, "PresenterView")
			if sent, err := host.SetPlayerListPresentation(name, false, label, 42); err != nil || !sent {
				t.Fatalf("set player list presentation: queued=%t, err=%v", sent, err)
			}
			assertPacket(peer, changed.Bytes())
			assertPacket(observer, changed.Bytes())
			late := openChatTestPeer(t, target.addr, "PresenterLate")
			var row protocol.Buffer
			row.UUID(uuid)
			row.String(name)
			row.Raw([]byte{0, 0, 1, 0}) // properties, chat, creative, unlisted
			var suffix protocol.Buffer
			suffix.Bool(true)
			suffix.Raw(labelNBT)
			suffix.VarInt(42)
			suffix.Bool(false)
			var found bool
			for _, p := range late.InitialPackets() {
				if p.ID == server.IDPlayPlayerInfoUpdate {
					if index := bytes.Index(p.Data, row.Bytes()); index >= 0 {
						r := protocol.NewPacketReader(p.Data[index+row.Len():])
						if _, err := r.VarInt(); err != nil { // latency
							t.Fatal(err)
						}
						tail, err := r.Read(suffix.Len())
						if err != nil || !bytes.Equal(tail, suffix.Bytes()) {
							t.Fatalf("late join Player Info display fields %x, want %x: %v", tail, suffix.Bytes(), err)
						}
						found = true
						break
					}
				}
			}
			if !found {
				t.Fatal("late join missed the updated Player Info row")
			}
			if sent, err := host.SetPlayerListPresentation(name, true, nil, 0); err != nil || !sent {
				t.Fatalf("reset player list presentation: queued=%t, err=%v", sent, err)
			}
			for _, p := range []*conformance.PlayClient{peer, observer, late} {
				assertPacket(p, reset.Bytes())
			}

			// Two individually valid rows exceed the combined frame budget.
			part := strings.Repeat("x", 60_000)
			extra := nbt.List{Elem: nbt.TagString}
			for range 18 {
				extra.Items = append(extra.Items, part)
			}
			display := map[string]any{"text": "Large", "extra": extra}
			observerName := observer.Username()
			for _, username := range []string{name, observerName} {
				if sent, err := host.SetPlayerListPresentation(username, true, display, 0); err != nil || !sent {
					t.Fatalf("set large display for %s: queued=%t, err=%v", username, sent, err)
				}
			}
			var large nbt.List
			large.Elem = nbt.TagString
			for range 36 {
				large.Items = append(large.Items, part)
			}
			if sent, err := host.SetPlayerListPresentation(name, true, large, 0); err == nil || sent {
				t.Fatalf("oversize display: queued=%t, err=%v", sent, err)
			}
			split := openChatTestPeer(t, target.addr, "PresenterSplit")
			wantLarge := map[[16]byte]bool{uuid: true, server.OfflineUUID(observerName): true}
			for _, p := range split.InitialPackets() {
				if p.ID != server.IDPlayPlayerInfoUpdate || len(p.Data) < 1_000_000 {
					continue
				}
				r := protocol.NewPacketReader(p.Data)
				mask, _ := r.Byte()
				count, _ := r.VarInt()
				id, err := r.UUID()
				if mask != 0xff || count != 1 || err != nil || !wantLarge[id] {
					t.Fatalf("large player-list frame mask %#x, count %d and UUID %x: %v", mask, count, id, err)
				}
				delete(wantLarge, id)
			}
			if len(wantLarge) != 0 {
				t.Fatalf("late join missed %d large player-list rows", len(wantLarge))
			}
		})
	}
}
