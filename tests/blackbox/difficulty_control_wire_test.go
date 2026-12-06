package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestDifficultyControlWireParity(t *testing.T) {
	const operator = "DifficultyOp"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(operator)}, func(s *server.Server) {
		s.SetOpLevel(operator, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			admin := openChatTestPeer(t, target.addr, operator)
			observer := openChatTestPeer(t, target.addr, "DifficultyGuest")
			change := func(value int32) []byte {
				var b protocol.Buffer
				b.VarInt(value)
				return b.Bytes()
			}
			update := func(id int32, body, want []byte) {
				sendChatWirePacket(t, admin, id, body)
				assertDifficultyUpdate(t, admin, want)
				assertDifficultyUpdate(t, observer, want)
			}
			update(server.IDPlayChangeDifficultySB, change(2), []byte{2, 0})
			update(server.IDPlayChangeDifficultySB, change(7), []byte{3, 0})
			update(server.IDPlayChangeDifficultySB, change(-3), []byte{1, 0})
			update(server.IDPlayLockDifficultySB, []byte{255}, []byte{1, 1})
			// An update from this change would be ahead of the unlock on both streams.
			sendChatWirePacket(t, admin, server.IDPlayChangeDifficultySB, change(2))
			update(server.IDPlayLockDifficultySB, []byte{0}, []byte{1, 0})
			update(server.IDPlayChangeDifficultySB, change(128), []byte{0, 0})
		})
	}
}

func assertDifficultyUpdate(t *testing.T, peer *conformance.PlayClient, want []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		return p.ID == server.IDPlayChangeDifficultyCB || p.ID == server.IDPlayDisconnect
	})
	if err != nil {
		t.Fatalf("waiting for %s difficulty update %x: %v", peer.Username(), want, err)
	}
	if p.ID != server.IDPlayChangeDifficultyCB || !bytes.Equal(p.Data, want) {
		t.Fatalf("%s received packet %#x with body %x, want difficulty update %x", peer.Username(), p.ID, p.Data, want)
	}
}
