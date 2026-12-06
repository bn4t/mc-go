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

func TestLeashDetachWireParity(t *testing.T) {
	const name, watcherName = "LeashWireActor", "LeashWireWatch"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	linkID := server.LatestVersion().IDs.PlaySetEntityLink
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			watch := openChatTestPeer(t, target.addr, watcherName)
			capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos)
			if err := peer.Move(.5, -60, .5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			capturePlayCommand(t, peer, "item replace entity @s hotbar.0 with minecraft:lead")
			if err := peer.Command(`summon sheep 1.5 -60 0.5 {NoAI:1b,NoGravity:1b}`); err != nil {
				t.Fatal(err)
			}
			wait := func(client *conformance.PlayClient, match func(p conformance.Packet) bool) conformance.Packet {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				p, err := client.WaitPacket(ctx, match)
				if err != nil {
					t.Fatalf("%s waiting for leash traffic: %v", client.Username(), err)
				}
				return p
			}
			sheepType, _ := server.EntityTypeID("sheep")
			var sheep int32
			for _, client := range []*conformance.PlayClient{peer, watch} {
				wait(client, func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySpawnEntity {
						return false
					}
					r := protocol.NewPacketReader(p.Data)
					eid, _ := r.VarInt()
					_, _ = r.UUID()
					kind, err := r.VarInt()
					if err != nil || kind != sheepType || sheep != 0 && eid != sheep {
						return false
					}
					sheep = eid
					return true
				})
			}
			interact := func() {
				t.Helper()
				var b protocol.Buffer
				b.VarInt(sheep)
				b.VarInt(0)
				b.Raw(lpVec3(0, 0.5, 0))
				b.Bool(false)
				sendChatWirePacket(t, peer, server.IDPlayInteractSB, b.Bytes())
			}
			assertLink := func(holder int32) {
				t.Helper()
				var want protocol.Buffer
				want.Int(sheep)
				want.Int(holder)
				for _, client := range []*conformance.PlayClient{peer, watch} {
					p := wait(client, func(p conformance.Packet) bool { return p.ID == linkID })
					if !bytes.Equal(p.Data, want.Bytes()) {
						t.Errorf("%s link %x, want %x", client.Username(), p.Data, want.Bytes())
					}
				}
			}
			interact()
			assertLink(peer.EntityID)
			capturePlayCommand(t, peer, "clear @s")
			interact()
			assertLink(0)
		})
	}
}
