//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The roster is global, entity tracking is local. Close, kick and
// replacement all retire the old body before removing the profile.
func TestRosterDepartureParity(t *testing.T) {
	const nearName = "NearRoster"
	const farName = "FarRoster"
	const name = "RosterExit"
	uuid := server.OfflineUUID(name)
	var remove protocol.Buffer
	remove.VarInt(1)
	remove.UUID(uuid)
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{"ops.json": opsJSONFor(nearName, farName, name)}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			near := joinBoatViewer(t, ctx, host.addr, nearName, 8.5)
			near.command("gamerule minecraft:spawn_mobs false")
			near.command("difficulty peaceful")
			far := joinBoatViewer(t, ctx, host.addr, farName, 328.5)
			viewers := []*entityReachProbe{near, far}
			for _, p := range viewers {
				p.query(p.client.EntityID, nil)
			}
			for _, action := range []string{"close", "kick", "close", "kick", "replace"} {
				leaving := joinBoatViewer(t, ctx, host.addr, name, 10.5)
				id := leaving.client.EntityID
				var drop protocol.Buffer
				drop.VarInt(1)
				drop.VarInt(id)
				var trace [2][]string
				watch := func(i int) func(conformance.Packet) {
					return func(q conformance.Packet) {
						var label string
						switch q.ID {
						case server.IDPlayPlayerInfoUpdate:
							if len(q.Data) > 0 && q.Data[0]&1 != 0 && bytes.Contains(q.Data, uuid[:]) {
								label = "profile"
							}
						case server.IDPlaySpawnEntity:
							r := protocol.NewPacketReader(q.Data)
							eid, err := r.VarInt()
							who, e := r.UUID()
							if err != nil || e != nil {
								t.Fatalf("bad spawn %x", q.Data)
							}
							if who == uuid {
								label = fmt.Sprintf("spawn.%d", eid)
							}
						case server.IDPlayRemoveEntity:
							r := protocol.NewPacketReader(q.Data)
							count, err := r.VarInt()
							if err != nil || count < 0 || int(count) > r.Remaining() {
								t.Fatalf("bad removal %x", q.Data)
							}
							for range count {
								entity, err := r.VarInt()
								if err != nil {
									t.Fatal(err)
								}
								if entity == id {
									if !bytes.Equal(q.Data, drop.Bytes()) {
										t.Fatalf("body removal %x want %x", q.Data, drop.Bytes())
									}
									label = "despawn"
								}
							}
						case server.IDPlayPlayerInfoRemove:
							if !bytes.Equal(q.Data, remove.Bytes()) {
								t.Fatalf("profile removal %x want %x", q.Data, remove.Bytes())
							}
							label = "remove"
						case server.IDPlaySystemChatCB:
							if !bytes.Contains(q.Data, []byte(name)) {
								return
							}
							switch chatKey(q.Data) {
							case "multiplayer.player.left":
								label = "left"
							case "multiplayer.player.joined":
								label = "joined"
							case "commands.kick.success":
								label = "kick"
							case "chat.type.admin":
								if bytes.Contains(q.Data, []byte("commands.kick.success")) {
									label = "admin"
								}
							}
						}
						if label != "" {
							trace[i] = append(trace[i], label)
						}
					}
				}
				join := func(i int, entity int32) []string {
					events := []string{"joined", "profile"}
					if i == 0 {
						events = append(events, fmt.Sprintf("spawn.%d", entity))
					}
					return events
				}
				verify := func(i int, want []string) {
					t.Helper()
					p := viewers[i]
					p.query(p.client.EntityID, watch(i))
					if !slices.Equal(trace[i], want) {
						t.Fatalf("%s viewer %d got %v want %v", action, i, trace[i], want)
					}
					trace[i] = nil
				}
				for i := range viewers {
					verify(i, join(i, id))
				}
				var next *entityReachProbe
				switch action {
				case "close":
					if err := leaving.client.Close(); err != nil {
						t.Fatal(err)
					}
				case "kick":
					if err := near.client.Command("kick " + name + " round2"); err != nil {
						t.Fatal(err)
					}
				case "replace":
					next = joinBoatViewer(t, ctx, host.addr, name, 11.5)
					if next.client.EntityID == id {
						t.Fatal("reused active entity ID")
					}
				}
				var feedbackFirst bool
				for i, p := range viewers {
					waitNoteUsePacket(t, p.ctx, p.client, "roster removal", func(q conformance.Packet) bool {
						watch(i)(q)
						return q.ID == server.IDPlayPlayerInfoRemove
					})
					want := []string{"left"}
					if i == 0 {
						want = append(want, "despawn")
					}
					want = append(want, "remove")
					if action == "kick" {
						// Native command feedback can precede the connection
						// teardown or follow it. Both viewers see the same
						// ordering and neither sees feedback inside it.
						reply := []string{"kick", "admin"}[i]
						if i == 0 {
							feedbackFirst = len(trace[i]) > 0 && trace[i][0] == reply
						}
						if feedbackFirst {
							want = append([]string{reply}, want...)
						} else {
							want = append(want, reply)
						}
					}
					if next != nil {
						want = append(want, join(i, next.client.EntityID)...)
					}
					verify(i, want)
				}
			}
		})
	}
}

// Both supported Java profiles use the same tracked-body and list
// removal order. Observe the older protocol with its own client and jar.
func TestRosterDeparture775Parity(t *testing.T) {
	jar := blackboxJar775(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	oracle, stop := startVanilla(t, jar, port)
	defer stop()
	for _, host := range []struct{ name, addr string }{{"vanilla", oracle}, {"mc-go", requireMcGoOnly(t)}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			join := func(name string) *conformance.PlayClient {
				client, err := conformance.OpenPlay(ctx, conformance.Config{Endpoint: host.addr, Protocol: 775, Version: "26.1", Username: name, Timeout: 30 * time.Second})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { client.Close() })
				return client
			}
			const name = "ProfileAway"
			viewer, peer := join("RosterLook"), join(name)
			uuid := server.OfflineUUID(name)
			var spawn, entity, profile protocol.Buffer
			spawn.VarInt(peer.EntityID)
			spawn.UUID(uuid)
			entity.VarInt(1)
			entity.VarInt(peer.EntityID)
			profile.VarInt(1)
			profile.UUID(uuid)
			// Wait for this body to be tracked before ending its connection.
			var tracked, paired bool
			var track, untrack protocol.Buffer
			track.VarInt(0)
			track.Bool(true)
			track.UUID(uuid)
			untrack.VarInt(1)
			untrack.Bool(true)
			untrack.UUID(uuid)
			untrack.String("minecraft:default")
			untrack.Bool(false)
			untrack.VarInt(0)
			if _, err := viewer.WaitPacket(ctx, func(q conformance.Packet) bool {
				tracked = tracked || q.ID == 0x8a && bytes.HasPrefix(q.Data, track.Bytes())
				paired = paired || q.ID == 0x01 && bytes.HasPrefix(q.Data, spawn.Bytes())
				return tracked && paired
			}); err != nil {
				t.Fatal(err)
			}
			if err := peer.Close(); err != nil {
				t.Fatal(err)
			}
			var trace []int32
			_, err := viewer.WaitPacket(ctx, func(q conformance.Packet) bool {
				if q.ID == 0x4d && bytes.Equal(q.Data, entity.Bytes()) {
					trace = append(trace, q.ID)
				}
				if q.ID == 0x8a {
					if !bytes.Equal(q.Data, untrack.Bytes()) {
						t.Fatalf("775 untrack %x want %x", q.Data, untrack.Bytes())
					}
					trace = append(trace, q.ID)
				}
				if q.ID == 0x45 && bytes.Equal(q.Data, profile.Bytes()) {
					trace = append(trace, q.ID)
					return true
				}
				return false
			})
			if err != nil || !slices.Equal(trace, []int32{0x4d, 0x8a, 0x45}) {
				t.Fatalf("profile 775 removals %x, want entity, waypoint then profile, err %v", trace, err)
			}
		})
	}
}
