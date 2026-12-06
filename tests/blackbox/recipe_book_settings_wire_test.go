package blackbox

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestRecipeBookSettingsWireParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, nil, func(s *server.Server) {
		s.DataPath = filepath.Join(t.TempDir(), "players.json")
	})
	defer targets.cleanup()
	const name = "BookSettingsWire"
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			want := initialBookSettings(t, peer)
			want[2], want[3] = 1, 1
			sendChatWirePacket(t, peer, server.IDPlayRecipeBookChangeSettingsSB, []byte{1, 0xff, 2})
			if err := peer.Command("list"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
			defer cancel()
			reply, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayRecipeBookSet || p.ID == server.IDPlayDisconnect ||
					p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("commands.list.players"))
			})
			if err != nil || reply.ID != server.IDPlaySystemChatCB {
				t.Fatalf("settings change yielded packet %#x, body %x, error %v", reply.ID, reply.Data, err)
			}
			if err := peer.Close(); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(5 * time.Second)
			for fetchStatus(t, target.addr).Players.Online != 0 {
				if time.Now().After(deadline) {
					t.Fatal("source session did not close")
				}
				time.Sleep(50 * time.Millisecond)
			}
			rejoined := openChatTestPeer(t, target.addr, name)
			if got := initialBookSettings(t, rejoined); !bytes.Equal(got, want) {
				t.Fatalf("rejoined book settings %x, want %x", got, want)
			}
		})
	}
}

func initialBookSettings(t *testing.T, peer *conformance.PlayClient) []byte {
	t.Helper()
	for _, p := range peer.InitialPackets() {
		if p.ID == server.IDPlayRecipeBookSet {
			if len(p.Data) != 8 {
				t.Fatalf("book settings body %x, want eight booleans", p.Data)
			}
			return bytes.Clone(p.Data)
		}
	}
	t.Fatal("join burst contained no recipe-book settings")
	return nil
}
