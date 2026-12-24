//go:build blackbox

package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Both viewers must have the same llama before the punch. Keep the
// listener's stream intact, including the stepped ticks and queries.
func TestLlamaSpitParity(t *testing.T) {
	for _, tc := range []struct {
		name          string
		age           int
		nbt           string
		shots, sounds int
	}{
		{"before_first_tick", 0, "", 0, 0},
		{"silent", 1, ",Silent:1b", 1, 0},
		{"retaliation", 10, "", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const actor, listener = "SpitOwner", "SpitListener"
			targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{"ops.json": opsJSONFor(actor, listener)}, func(s *server.Server) { s.ViewDistance = 3 })
			defer targets.cleanup()
			for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(host.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
					defer cancel()
					join := func(name string, pos [3]float64) *entityReachProbe {
						t.Helper()
						c := compactSaveOpen(t, ctx, host.addr, 776, name)
						placeNoteUsePlayer(t, ctx, c, pos)
						return &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
					}
					owner := join(actor, [3]float64{9.5, -60, 12.25})
					other := join(listener, [3]float64{11.5, -60, 10.5})
					movingBorderReply(t, owner.command("tick freeze"), "commands.tick.status.frozen")
					movingBorderReply(t, owner.command("gamemode survival"), "commands.gamemode.success.self")
					movingBorderReply(t, other.command("gamemode survival"), "commands.gamemode.success.self")
					// Glass confines the animal, the top slab keeps the line of sight open.
					for _, args := range []string{
						"8 -61 8 8 -58 13 glass", "10 -61 8 10 -58 13 glass",
						"8 -61 8 10 -58 8 glass", "8 -61 13 10 -58 13 glass",
						"9 -60 11 9 -60 11 smooth_stone_slab[type=top]",
					} {
						movingBorderReply(t, owner.command("fill "+args), "commands.fill.success")
					}
					noteUseCondition(t, owner.movingBorderDriver, "if entity @s[x=9.5,y=-60,z=12.25,distance=..0.001,gamemode=survival]")
					noteUseCondition(t, other.movingBorderDriver, "if entity @s[x=11.5,y=-60,z=10.5,distance=..0.001,gamemode=survival]")
					p := &mobAirProbe{entityReachProbe: other, start: other.age()}
					if err := owner.client.Command("summon llama 9.5 -60 9.5 {PersistenceRequired:1b" + tc.nbt + "}"); err != nil {
						t.Fatal(err)
					}
					llama := waitEntityAtBB(t, owner.client, "llama", 9.5, -60, 9.5)
					if got := waitEntityAtBB(t, other.client, "llama", 9.5, -60, 9.5); got != llama {
						t.Fatalf("listener saw %d, actor saw %d", got, llama)
					}
					var spit int32
					var origin [3]float64
					var shots, sounds, punches, hits, removals int
					shooter, victim := llama, owner.client.EntityID
					observe := func(q conformance.Packet) {
						r := protocol.NewPacketReader(q.Data)
						switch q.ID {
						case server.IDPlaySpawnEntity:
							sp, ok := dfDecodeSpawn(q.Data)
							if !ok {
								t.Fatalf("bad spawn %x", q.Data)
							}
							if sp.typ == mustEType(t, "llama_spit") {
								t.Logf("spit id %d data %d at %g %g %g", sp.eid, sp.data, sp.x, sp.y, sp.z)
								if sp.eid <= 0 || sp.data != llama || !(sp.x >= 8.9 && sp.x <= 10.1 && sp.z >= 10 && sp.z <= 11.6 && sp.y == -58.32350001484156) {
									t.Fatalf("unexpected llama spit %x", q.Data)
								}
								spit = sp.eid
								origin = [3]float64{sp.x, sp.y, sp.z}
								shots++
							}
						case server.LatestVersion().IDs.PlaySound:
							id, err := r.VarInt()
							if err != nil {
								t.Fatal(err)
							}
							if id != 946 {
								return
							}
							src, a := r.VarInt()
							x, b := r.Int()
							y, d := r.Int()
							z, e := r.Int()
							vol, f := r.Float()
							pitch, g := r.Float()
							seed, h := r.Long()
							t.Logf("spit sound source %d at %d %d %d volume %g pitch %g seed %d", src, x, y, z, vol, pitch, seed)
							if a != nil || b != nil || d != nil || e != nil || f != nil || g != nil || h != nil || r.Remaining() != 0 || src != 6 || vol != 1 || seed == 0 || y != -480 || !(pitch >= .8 && pitch <= 1.2) || x < 72 || x > 80 || z < 72 || z > 88 {
								t.Errorf("unexpected spit sound %x", q.Data)
							}
							sounds++
						case server.IDPlayDamageEvent:
							who, a := r.VarInt()
							kind, b := r.VarInt()
							cause, d := r.VarInt()
							direct, e := r.VarInt()
							pos, f := r.Bool()
							t.Logf("damage target=%d kind=%d cause=%d direct=%d", who, kind, cause, direct)
							if a != nil || b != nil || d != nil || e != nil || f != nil || pos || r.Remaining() != 0 {
								t.Fatalf("invalid damage %x", q.Data)
							}
							switch {
							case who == llama && kind == 34 && cause == victim+1 && direct == victim+1:
								punches++
							case who == victim && kind == 38 && cause == shooter+1 && spit > 0 && direct == spit+1:
								hits++
							default:
								t.Errorf("unexpected damage %x", q.Data)
							}
						case server.IDPlayRemoveEntity:
							n, err := r.VarInt()
							if err != nil || n < 0 || int(n) > r.Remaining() {
								t.Fatal("invalid removal")
							}
							for range n {
								id, err := r.VarInt()
								if err != nil {
									t.Fatal(err)
								}
								if id == spit && spit > 0 {
									removals++
								}
							}
						}
					}
					if tc.age > 0 {
						p.stepWatching(tc.age, observe)
					}
					before := other.query(llama, observe)
					hp, ok := before["Health"].(float32)
					if !ok || hp <= 0 {
						t.Fatalf("initial health %v", before["Health"])
					}
					sendChatWirePacket(t, owner.client, server.IDPlayAttackSB, protocol.AppendVarInt(nil, llama))
					after := owner.query(llama, nil)
					if health, ok := after["Health"].(float32); !ok || !(health > 0 && health < hp) {
						t.Fatalf("punch did not land: %v to %v", hp, after["Health"])
					}
					other.query(llama, observe)
					if punches != 1 || shots != 0 || sounds != 0 {
						t.Fatalf("before step: punches=%d shots=%d sounds=%d", punches, shots, sounds)
					}
					// The target scan runs on alternate living ticks. Its phase flips
					// with the entity ID. A projectile starts moving the tick after
					// launch, regardless of how soon it hits.
					elapsed := 0
					if tc.shots != 0 {
						elapsed = 42 - (tc.age+int(llama))%2
						p.stepWatching(elapsed-1, observe)
						other.query(llama, observe)
						if shots != 0 || sounds != 0 || hits != 0 {
							t.Fatalf("early retaliation at tick %d", elapsed-1)
						}
						p.stepWatching(1, observe)
						other.query(llama, observe)
						if shots != 1 || sounds != tc.sounds || hits != 0 || removals != 0 {
							t.Fatalf("launch at %d: shots=%d sounds=%d hits=%d removals=%d", elapsed, shots, sounds, hits, removals)
						}
						if pos := entityVectorBB(t, other.query(spit, observe), "Pos"); pos != origin {
							t.Fatalf("launch position %v moved to %v on the same tick", origin, pos)
						}
					}
					p.stepWatching(200-elapsed, observe)
					live := other.query(victim, observe)
					t.Logf("after 200 ticks: health %v, spawn=%d sound=%d hit=%d removal=%d", live["Health"], shots, sounds, hits, removals)
					if punches != 1 || shots != tc.shots || sounds != tc.sounds || hits != tc.shots || removals != tc.shots {
						t.Fatalf("punch, spit, sound, hit and removal = %d %d %d %d %d, want 1 %d %d %d %d", punches, shots, sounds, hits, removals, tc.shots, tc.sounds, tc.shots, tc.shots)
					}
				})
			}
		})
	}
}
