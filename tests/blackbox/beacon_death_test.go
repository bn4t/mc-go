//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The witness sees the old body disappear, the two drops in order,
// and the new player pair. Distinguish a completed animation from
// immediate respawn without relying on a wall-clock quiet period.
func TestBeaconDeathPaymentParity(t *testing.T) {
	for _, phase := range []string{"complete", "early"} {
		t.Run(phase, func(t *testing.T) {
			withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
				a, b := p.a, p.b
				t := a.t
				b.command("gamerule keep_inventory true", "commands.gamerule.set")
				a.command("gamemode survival @s", "commands.gamemode.success.self")
				p.open(a, 1, 4)
				p.take()
				p.pay(4)

				event := func(q conformance.Packet) string {
					r := protocol.NewPacketReader(q.Data)
					id, e := r.Int()
					code, f := r.Byte()
					if e != nil || f != nil || r.Remaining() != 0 {
						t.Fatalf("invalid event %x", q.Data)
					}
					if id == a.peer.EntityID && (code == 3 || code == 60) {
						return fmt.Sprintf("event=%d", code)
					}
					return ""
				}
				var owner []string
				returned := false
				a.extra = append(a.extra, server.IDPlayCombatDeath, server.IDPlayRespawn, server.IDPlaySetPlayerInventory)
				a.observe = func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlayCombatDeath:
						id, err := r.VarInt()
						if err != nil || id != a.peer.EntityID {
							t.Fatalf("bad death packet %x", q.Data)
						}
						owner = append(owner, "death")
					case server.IDPlayEntityEvent:
						if f := event(q); f != "" {
							owner = append(owner, f)
						}
					case server.IDPlayRemoveEntity:
						n, e := r.VarInt()
						id, f := r.VarInt()
						if e != nil || f != nil || n != 1 || id != b.peer.EntityID || r.Remaining() != 0 {
							t.Fatalf("unexpected owner unpair %x", q.Data)
						}
						owner = append(owner, "unpair")
					case server.IDPlayRespawn:
						returned = true
						owner = append(owner, "respawn")
					case server.IDPlayContainerClose, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem, server.IDPlaySpawnEntity:
						if !returned {
							t.Fatalf("old body received %#x %x", q.ID, q.Data)
						}
					}
				}
				b.extra = append(b.extra, server.IDPlayPlayerInfoRemove, server.LatestVersion().IDs.PlayMoveEntityPos)
				watchBeaconRemovalBB(b, a, 6.5)
				removal := b.observe
				b.observe = func(q conformance.Packet) {
					switch q.ID {
					case server.IDPlayEntityEvent:
						if f := event(q); f != "" {
							b.events = append(b.events, f)
						}
						return
					case server.IDPlaySpawnEntity:
						r := protocol.NewPacketReader(q.Data)
						id, e := r.VarInt()
						uuid, f := r.UUID()
						kind, g := r.VarInt()
						if e != nil || f != nil || g != nil {
							t.Fatalf("invalid spawn %x", q.Data)
						}
						if player, _ := server.EntityTypeID("player"); kind == player {
							if id != a.peer.EntityID || uuid != server.OfflineUUID("Powers") {
								t.Fatalf("wrong player pair %x", q.Data)
							}
							b.events = append(b.events, "player")
							return
						}
					case server.IDPlayPlayerInfoRemove, server.IDPlayRemoveEntity, server.IDPlayEntityMetadata, server.LatestVersion().IDs.PlayMoveEntityPos:
					default:
						return
					}
					removal(q)
				}
				check := func(label string, own, seen []string) {
					t.Helper()
					if !slices.Equal(owner, own) || !slices.Equal(b.events, seen) {
						t.Fatalf("%s owner %v want %v, witness %v want %v", label, owner, own, b.events, seen)
					}
					t.Logf("%s owner %v witness %v", label, owner, b.events)
				}
				b.command("kill Powers", "commands.kill.success.single")
				if phase == "complete" {
					b.waitPlayerFrames("BeaconTicks", 27)
				}
				a.now()
				own := []string{"death", "event=3"}
				seen := []string{"event=3"}
				drops := []string{"remove", "item", "stack=4", "item", "stack=1"}
				if phase == "complete" {
					own = append(own, "event=60", "unpair")
					seen = append(seen, "event=60")
					seen = appendBeaconUpdatesBB(append(seen, drops...), b.events)
				}
				check("dead", own, seen)
				var req protocol.Buffer
				req.VarInt(0)
				sendChatWirePacket(t, a.peer, server.IDPlayClientStatusSB, req.Bytes())
				b.waitPlayerFrames("BeaconTicks", 6)
				a.now()
				if phase == "early" {
					own = append(own, "unpair")
					seen = append(seen, drops...)
				}
				seen = append(seen, "player")
				if phase == "early" {
					seen = appendBeaconUpdatesBB(seen, b.events)
				}
				check("respawn", append(own, "respawn"), seen)
			})
		})
	}
}
