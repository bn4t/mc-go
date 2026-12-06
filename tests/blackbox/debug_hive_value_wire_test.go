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

func TestDebugHiveValueWireParity(t *testing.T) {
	const op = "DebugHiveOp"
	const beeHives = 7
	const beehive = 912
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(op, 4)
	})
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			capturePlayCommand(t, peer, "tp @s -1.5 -60 0.5", server.IDPlaySyncPos)
			var prefix protocol.Buffer
			prefix.Position(-5, -58, 2)
			prefix.VarInt(beeHives)
			matches := func(p conformance.Packet) bool {
				return p.ID == ids.PlayDebugBlockValue && bytes.HasPrefix(p.Data, prefix.Bytes())
			}
			wait := func(want []byte, seen ...conformance.Packet) {
				t.Helper()
				check := func(p conformance.Packet) {
					t.Helper()
					if got := p.Data[prefix.Len():]; !bytes.Equal(got, want) {
						t.Fatalf("hive debug value %x, want %x", got, want)
					}
				}
				for _, p := range seen {
					if matches(p) {
						check(p)
						return
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, matches)
				if err != nil {
					t.Fatalf("waiting for hive debug value %x: %v", want, err)
				}
				check(p)
			}
			present := func(occupants byte, honey byte, sedated bool) []byte {
				var b protocol.Buffer
				b.Bool(true)
				b.VarInt(beehive)
				b.Byte(occupants)
				b.Byte(honey)
				b.Bool(sedated)
				return b.Bytes()
			}
			for _, p := range capturePlayCommand(t, peer, "setblock -5 -58 2 minecraft:beehive[honey_level=2]", ids.PlayDebugBlockValue) {
				if matches(p) {
					t.Fatalf("hive value arrived before subscription: %x", p.Data)
				}
			}
			sendChatWirePacket(t, peer, server.IDPlayDebugSubscriptionRequestSB, []byte{1, beeHives})
			wait(present(0, 2, false))
			const load = `setblock -5 -58 2 minecraft:beehive[honey_level=4]{bees:[{entity_data:{id:"minecraft:bee"},ticks_in_hive:0,min_ticks_in_hive:9999}]}`
			wait(present(1, 4, false), capturePlayCommand(t, peer, load, ids.PlayDebugBlockValue)...)
			wait(present(1, 4, true), capturePlayCommand(t, peer, "setblock -5 -59 2 minecraft:campfire", ids.PlayDebugBlockValue)...)
			wait([]byte{0}, capturePlayCommand(t, peer, "setblock -5 -58 2 minecraft:air", ids.PlayDebugBlockValue)...)
		})
	}
}
