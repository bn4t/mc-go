package blackbox

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRecipeBookSettingsWireParity(t *testing.T) {
	const name, observer = "BookSettingsWire", "BookWireWatch"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		dir := t.TempDir()
		s.DataPath = filepath.Join(dir, "players.json")
		s.WorldPath = filepath.Join(dir, "world.json")
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			watcher := openChatTestPeer(t, target.addr, observer)
			peer := openChatTestPeer(t, target.addr, name)
			if got := initialBookSettings(t, peer); !bytes.Equal(got, make([]byte, 8)) {
				t.Fatalf("initial book settings %x, want eight false flags", got)
			}
			for _, change := range [][]byte{{0, 1, 0}, {1, 0xff, 2}, {2, 0, 1}, {3, 0, 0}} {
				sendChatWirePacket(t, peer, server.IDPlayRecipeBookChangeSettingsSB, change)
			}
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
			saveBookSettings := func(client *conformance.PlayClient) {
				t.Helper()
				var replies []string
				for _, packet := range capturePlayCommand(t, client, "save-all flush") {
					if packet.ID == server.IDPlaySystemChatCB {
						key := chatKey(packet.Data)
						if key == "commands.save.success" {
							return
						}
						replies = append(replies, key)
					}
				}
				t.Fatalf("server did not confirm the player-data save, replies %q", replies)
			}
			saveBookSettings(peer)
			if err := peer.Close(); err != nil {
				t.Fatal(err)
			}
			var remove protocol.Buffer
			remove.VarInt(1)
			remove.UUID(server.OfflineUUID(name))
			leave, cancelLeave := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancelLeave()
			if _, err := watcher.WaitPacket(leave, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayPlayerInfoRemove && bytes.Equal(p.Data, remove.Bytes())
			}); err != nil {
				t.Fatalf("waiting for closed player's removal: %v", err)
			}
			rejoined := openChatTestPeer(t, target.addr, name)
			want := []byte{1, 0, 1, 1, 0, 1, 0, 0}
			if got := initialBookSettings(t, rejoined); !bytes.Equal(got, want) {
				t.Fatalf("rejoined book settings %x, want %x", got, want)
			}
			sendChatWirePacket(t, rejoined, server.IDPlayRecipeBookChangeSettingsSB, []byte{3, 1, 1})
			saveBookSettings(rejoined)
			if err := rejoined.Command("reload"); err != nil {
				t.Fatal(err)
			}
			reload, cancelReload := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancelReload()
			sawRecipes := false
			for {
				packet, err := rejoined.WaitPacket(reload, func(p conformance.Packet) bool {
					return p.ID == server.IDPlayUpdateRecipes || p.ID == server.IDPlayRecipeBookSet || p.ID == server.IDPlayDisconnect
				})
				if err != nil || packet.ID == server.IDPlayDisconnect {
					t.Fatalf("reload yielded packet %#x, body %x, error %v", packet.ID, packet.Data, err)
				}
				if packet.ID == server.IDPlayUpdateRecipes {
					sawRecipes = true
					continue
				}
				want[6], want[7] = 1, 1
				if !sawRecipes || !bytes.Equal(packet.Data, want) {
					t.Fatalf("reload book settings %x, want %x after recipes", packet.Data, want)
				}
				break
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
