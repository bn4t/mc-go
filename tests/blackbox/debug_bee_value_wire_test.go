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

func TestDebugBeeValueWireParity(t *testing.T) {
	const op = "DebugBeeOp"
	const bees = 1
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(op)}, func(s *server.Server) {
		s.OpsRequired = true
		s.SetOpLevel(op, 4)
	})
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	beeType, _ := server.EntityTypeID("bee")
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			capturePlayCommand(t, peer, "tp @s -1.5 -60 0.5", server.IDPlaySyncPos)
			capturePlayCommand(t, peer, "setblock -5 -58 2 minecraft:beehive")
			capturePlayCommand(t, peer, "setblock -4 -60 1 minecraft:dandelion")
			const summon = `summon minecraft:bee -2.5 -58 2.5 {NoAI:1b,NoGravity:1b,Tags:["DebugBee"],hive_pos:[I;-5,-58,2],flower_pos:[I;-4,-60,1]}`
			spawned := capturePlayCommand(t, peer, summon, ids.PlaySpawnEntity)
			spawnID := func(p conformance.Packet) int32 {
				if p.ID != ids.PlaySpawnEntity {
					return 0
				}
				r := protocol.NewPacketReader(p.Data)
				id, idErr := r.VarInt()
				_, uuidErr := r.UUID()
				typ, typeErr := r.VarInt()
				if idErr == nil && uuidErr == nil && typeErr == nil && typ == beeType {
					return id
				}
				return 0
			}
			var id int32
			for _, p := range spawned {
				if id = spawnID(p); id != 0 {
					break
				}
			}
			if id == 0 {
				ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return spawnID(p) != 0 })
				cancel()
				if err != nil {
					t.Fatalf("waiting for bee spawn: %v", err)
				}
				id = spawnID(p)
			}
			var prefix protocol.Buffer
			prefix.VarInt(id)
			prefix.VarInt(bees)
			matches := func(p conformance.Packet) bool {
				return p.ID == ids.PlayDebugEntityValue && bytes.HasPrefix(p.Data, prefix.Bytes())
			}
			wait := func(flower bool, seen ...conformance.Packet) {
				t.Helper()
				var expected protocol.Buffer
				expected.Raw(prefix.Bytes())
				expected.Bool(true) // value present
				expected.Bool(true) // hive position present
				expected.Position(-5, -58, 2)
				expected.Bool(flower)
				if flower {
					expected.Position(-4, -60, 1)
				}
				expected.VarInt(0) // travelling ticks
				expected.VarInt(0) // blacklisted hives
				check := func(p conformance.Packet) {
					t.Helper()
					if !bytes.Equal(p.Data, expected.Bytes()) {
						t.Fatalf("bee debug value %x, want %x", p.Data, expected.Bytes())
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
					t.Fatalf("waiting for debug value for bee %d: %v", id, err)
				}
				check(p)
			}
			sendChatWirePacket(t, peer, server.IDPlayDebugSubscriptionRequestSB, []byte{1, bees})
			wait(true)
			wait(false, capturePlayCommand(t, peer, "data remove entity @e[tag=DebugBee,limit=1] flower_pos", ids.PlayDebugEntityValue)...)
		})
	}
}
