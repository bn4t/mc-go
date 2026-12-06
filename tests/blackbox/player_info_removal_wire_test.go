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

func TestPlayerInfoRemovalWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const leavingName = "RosterLeaving"
	leaveUUID := server.OfflineUUID(leavingName)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			watcher := openChatTestPeer(t, target.addr, "RosterWatcher")
			leaving := openChatTestPeer(t, target.addr, leavingName)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			if _, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayPlayerInfoUpdate && bytes.Contains(p.Data, leaveUUID[:])
			}); err != nil {
				t.Fatalf("new roster entry: %v", err)
			}
			if err := leaving.Close(); err != nil {
				t.Fatal(err)
			}
			var want protocol.Buffer
			want.VarInt(1)
			want.UUID(leaveUUID)
			p, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayPlayerInfoRemove || p.ID == server.IDPlayDisconnect
			})
			if err != nil || p.ID != server.IDPlayPlayerInfoRemove || !bytes.Equal(p.Data, want.Bytes()) {
				t.Fatalf("roster removal = packet %#x, body %x, error %v, want body %x", p.ID, p.Data, err, want.Bytes())
			}
			assertPlayControlOutcome(t, watcher, "")
		})
	}
}
