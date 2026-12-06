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

func TestDebugRaidChunkWireParity(t *testing.T) {
	const op = "DebugRaidOp"
	const raidSubscription = 11
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(op)}, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		s.SetOpLevel(op, 4)
	})
	defer targets.cleanup()
	t.Cleanup(func() {
		if t.Failed() {
			vanillaLogTail(t)
		}
	})
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, op)
			capturePlayCommand(t, peer, "tp @s -9.5 -60 5.5", ids.PlaySyncPos)
			var prefix protocol.Buffer
			prefix.Long(0x00000000ffffffff) // chunk (-1, 0), X in the low 32 bits
			prefix.VarInt(raidSubscription)
			matches := func(p conformance.Packet) bool {
				return p.ID == ids.PlayDebugChunkValue && bytes.HasPrefix(p.Data, prefix.Bytes())
			}
			wait := func(want []byte, within time.Duration, seen ...conformance.Packet) {
				t.Helper()
				check := func(p conformance.Packet) {
					t.Helper()
					if got := p.Data[prefix.Len():]; !bytes.Equal(got, want) {
						t.Fatalf("raid debug body %x, want %x", got, want)
					}
				}
				for _, p := range seen {
					if matches(p) {
						check(p)
						return
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), within)
				defer cancel()
				p, err := peer.WaitPacket(ctx, matches)
				if err != nil {
					t.Fatalf("waiting for raid debug body %x: %v", want, err)
				}
				check(p)
			}
			sendChatWirePacket(t, peer, server.IDPlayDebugSubscriptionRequestSB, []byte{1, raidSubscription})
			wait([]byte{1, 0}, 15*time.Second)
			capturePlayCommand(t, peer, "setblock -6 -60 5 white_bed[part=head,facing=west]")
			capturePlayCommand(t, peer, "setblock -5 -60 5 white_bed[part=foot,facing=west]")
			capturePlayCommand(t, peer, "time set 6100")
			capturePlayCommand(t, peer, "summon villager -7.5 -60 5.5 {VillagerData:{type:plains,profession:none,level:1}}")
			isRaidOmen := func(p conformance.Packet) bool {
				if p.ID != ids.PlayUpdateMobEffect {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				entity, entityErr := r.VarInt()
				effect, effectErr := r.VarInt()
				return entityErr == nil && effectErr == nil && entity == peer.EntityID && effect == 34
			}
			seen := capturePlayCommand(t, peer, "effect give @s minecraft:bad_omen 120 0", ids.PlayUpdateMobEffect)
			converted := false
			for _, p := range seen {
				converted = converted || isRaidOmen(p)
			}
			if !converted {
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				_, err := peer.WaitPacket(ctx, isRaidOmen)
				cancel()
				if err != nil {
					t.Fatalf("waiting for Raid Omen: %v", err)
				}
			}
			var active protocol.Buffer
			active.Bool(true)
			active.VarInt(1)
			active.Position(-6, -60, 5)
			wait(active.Bytes(), 50*time.Second)
			wait([]byte{1, 0}, 15*time.Second, capturePlayCommand(t, peer, "difficulty peaceful", ids.PlayDebugChunkValue)...)
		})
	}
}
