package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestLowDiskWarningWireParity(t *testing.T) {
	const admin, moderator, guest = "DiskAdmin", "DiskModerator", "DiskGuest"
	ops := fmt.Sprintf(`[{"uuid":"%s","name":"%s","level":3},{"uuid":"%s","name":"%s","level":2}]`,
		server.DashUUID(server.OfflineUUID(admin)), admin, server.DashUUID(server.OfflineUUID(moderator)), moderator)
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, map[string]string{"ops.json": ops}, func(s *server.Server) {
		host = s
		s.OpsRequired = true
		s.SetOpLevel(admin, 3)
		s.SetOpLevel(moderator, 2)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			adminPeer := openChatTestPeer(t, target.addr, admin)
			modPeer := openChatTestPeer(t, target.addr, moderator)
			guestPeer := openChatTestPeer(t, target.addr, guest)
			if target.name == "vanilla" {
				invokeNativePacket(t, debugPort, "disk-warning")
			} else {
				host.SendLowDiskSpaceWarning()
			}
			const id = 0x32
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			p, err := adminPeer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id })
			cancel()
			if err != nil || len(p.Data) != 0 {
				t.Fatalf("admin warning %#x body %x: %v", p.ID, p.Data, err)
			}
			for _, peer := range []*conformance.PlayClient{modPeer, guestPeer} {
				for _, p := range capturePlayCommand(t, peer, "list", id) {
					if p.ID == id {
						t.Fatalf("unexpected warning to %s: %x", peer.Username(), p.Data)
					}
				}
			}
		})
	}
}
