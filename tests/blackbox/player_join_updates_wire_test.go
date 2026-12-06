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

func TestPlayerJoinUpdatesWireParity(t *testing.T) {
	const name = "PlayerJoinWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			initial := func(client *conformance.PlayClient, id int32) []byte {
				for _, p := range client.InitialPackets() {
					if p.ID == id {
						return p.Data
					}
				}
				t.Fatalf("%s has no initial packet %#x", client.Username(), id)
				return nil
			}
			if got := initial(peer, server.IDPlaySetHeldItemCB); !bytes.Equal(got, []byte{0}) {
				t.Fatalf("initial held slot body %x, want 00", got)
			}
			capturePlayCommand(t, peer, "tick freeze")
			capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5")
			capturePlayCommand(t, peer, "item replace entity @s hotbar.3 with minecraft:stone")
			capturePlayCommand(t, peer, "setblock 1 -60 0 stone")
			var pick protocol.Buffer
			pick.Position(1, -60, 0)
			pick.Bool(false)
			sendChatWirePacket(t, peer, server.IDPlayPickItemFromBlockSB, pick.Bytes())
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			held, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlaySetHeldItemCB || p.ID == server.IDPlayDisconnect
			})
			if err != nil || held.ID != server.IDPlaySetHeldItemCB || !bytes.Equal(held.Data, []byte{3}) {
				t.Fatalf("pick-block selected-slot packet %#x body %x error %v, want %#x body 03", held.ID, held.Data, err, server.IDPlaySetHeldItemCB)
			}

			const set = "setworldspawn 4 -59 8 30 -15"
			var spawn protocol.Buffer
			spawn.String("minecraft:overworld")
			spawn.Position(4, -59, 8)
			spawn.Float(30)
			spawn.Float(-15)
			findSpawn := func(cmd string) []byte {
				for _, p := range capturePlayCommand(t, peer, cmd, server.IDPlayDefaultSpawn) {
					if p.ID == server.IDPlayDefaultSpawn {
						return p.Data
					}
				}
				return nil
			}
			if got := findSpawn(set); !bytes.Equal(got, spawn.Bytes()) {
				t.Fatalf("spawn update body %x, want %x", got, spawn.Bytes())
			}
			if got := findSpawn(set); got != nil {
				t.Fatalf("unchanged spawn broadcast body %x", got)
			}
			joined := openChatTestPeer(t, target.addr, "SpawnJoinWire")
			if got := initial(joined, server.IDPlayDefaultSpawn); !bytes.Equal(got, spawn.Bytes()) {
				t.Fatalf("late join spawn body %x, want %x", got, spawn.Bytes())
			}
		})
	}
}
