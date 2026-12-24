package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestLowDiskWarningWireParity(t *testing.T) {
	// Exercise the actual privilege boundary, including an online change
	// in either direction between two notifications.
	names := []string{"DiskGuest", "DiskOne", "DiskTwo", "DiskThree", "DiskFour"}
	var entries []string
	for level, name := range names {
		if level == 0 {
			continue
		}
		entries = append(entries, fmt.Sprintf(`{"uuid":"%s","name":"%s","level":%d}`, server.DashUUID(server.OfflineUUID(name)), name, level))
	}
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, map[string]string{"ops.json": "[" + strings.Join(entries, ",") + "]"}, func(s *server.Server) {
		host = s
		s.OpsRequired = true
		for level, name := range names {
			if level != 0 {
				s.SetOpLevel(name, level)
			}
		}
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			var peers []*conformance.PlayClient
			for _, name := range names {
				peers = append(peers, openChatTestPeer(t, target.addr, name))
			}
			// Exactly one List per stream. Keep capturing through its reply
			// to catch duplicates and warnings on the wrong recipients.
			check := func(label string, want [5]int) {
				t.Helper()
				for i, peer := range peers {
					if err := peer.Command("list"); err != nil {
						t.Fatal(err)
					}
					count := 0
					_, err := peer.WaitPacket(ctx, func(q conformance.Packet) bool {
						switch q.ID {
						case 0x32:
							if len(q.Data) != 0 {
								t.Fatalf("%s %s payload %x", label, names[i], q.Data)
							}
							count++
						case server.IDPlayDisconnect:
							t.Fatalf("%s disconnected: %x", names[i], q.Data)
						case server.IDPlaySystemChatCB:
							return chatKey(q.Data) == "commands.list.players"
						}
						return false
					})
					if err != nil || count != want[i] {
						t.Fatalf("%s %s got %d warnings, want %d: %v", label, names[i], count, want[i], err)
					}
				}
			}
			warn := func() {
				if target.name == "vanilla" {
					invokeNativePacket(t, debugPort, "disk-warning")
				} else {
					host.SendLowDiskSpaceWarning()
				}
			}
			check("joined", [5]int{})
			warn()
			check("initial", [5]int{0, 0, 0, 1, 1})
			for _, action := range []struct{ cmd, key string }{
				{"deop DiskThree", "commands.deop.success"},
				{"op DiskGuest", "commands.op.success"},
			} {
				packets := capturePlayCommand(t, peers[4], action.cmd, 0x32)
				success := false
				for _, q := range packets {
					if q.ID == 0x32 {
						t.Fatal("warning without a save")
					}
					if q.ID == server.IDPlaySystemChatCB && chatKey(q.Data) == action.key {
						success = true
					}
				}
				if !success {
					t.Fatalf("missing success for %q", action.cmd)
				}
			}
			warn()
			check("roles changed", [5]int{1, 0, 0, 0, 1})
			check("quiet", [5]int{})
		})
	}
}
