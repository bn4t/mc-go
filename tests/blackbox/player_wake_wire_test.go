//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestManualWakeWireParity(t *testing.T) {
	const actor, near, far = "DozeOwner", "DozeNear", "DozeFar"
	tg := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(actor, near, far)}, func(s *server.Server) { s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
			defer cancel()
			a := joinBoatViewer(t, ctx, target.addr, actor, 8.5)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			w := joinBoatViewer(t, ctx, target.addr, near, 10.5)
			x := joinBoatViewer(t, ctx, target.addr, far, 148.5)
			movingBorderReply(t, a.command("gamemode survival"), "commands.gamemode.success.self")
			a.command("fill 0 -61 0 21 -61 18 stone")
			a.command("tp @s 8.5 -60 0.5 0 0")
			a.command("time set 13000")

			enableInventoryClock(a)
			movingBorderReply(t, a.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
			peers := []*entityReachProbe{a, w, x}
			var frame [3]int32

			type update struct {
				at   int32
				body string
			}
			var events [3][]update
			var teleport int32
			observe := func(i int) func(conformance.Packet) {
				return func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					raw := q.Data
					switch q.ID {
					case server.IDPlayUpdateScore:
						n, _ := r.String()
						k, _ := r.String()
						v, _ := r.VarInt()
						if n == actor && k == "ShopClock" {
							frame[i] = v
						}
						return
					case server.IDPlayBlockChangedAck, server.IDPlayBlockUpdateCB, 0x54:
					case server.IDPlaySyncPos:
						id, e := r.VarInt()
						if e != nil || i != 0 || id <= teleport {
							t.Fatalf("position marker %d after %d on peer %d", id, teleport, i)
						}
						teleport = id
						raw, _ = r.Read(r.Remaining())
					case server.IDPlayEntityAnimation, server.IDPlayEntityMetadata, 0x53:
						id, e := r.VarInt()
						if e != nil {
							t.Fatal(e)
						}
						if id != a.client.EntityID {
							return
						}
						raw, _ = r.Read(r.Remaining())
					default:
						return
					}
					events[i] = append(events[i], update{frame[i], fmt.Sprintf("%02x/%x", q.ID, raw)})
				}
			}
			settle := func() {
				waitInventoryFrames(a, observe(0))
				for i, p := range peers {
					p.query(p.client.EntityID, observe(i))
				}
			}
			wake := func() {
				// Action 0 always acts on the sender. Both the addressed player
				// and the signed jump strength are deliberately unrelated.
				var b protocol.Buffer
				b.VarInt(w.client.EntityID)
				b.VarInt(0)
				b.VarInt(-127)
				sendChatWirePacket(t, a.client, server.IDPlayPlayerCommandSB, b.Bytes())
			}
			type site struct {
				dir                     string
				x, z, dx, dz, yaw       int32
				exitX, exitZ            float64
				exitYaw                 float32
				repair, occupied, clear string
			}
			sites := []site{
				{"south", 8, 8, 0, 1, 0, 7.5, 8.5, -90, "ef10", "54/00000000000ffffc0284f19b04f4909c04", "54/00000000000ffffc0284b19c04f4d09c04"},
				{"north", 8, 8, 0, -1, 180, 9.5, 8.5, 89.99999, "eb10", "54/00000000000ffffc0294919b0484f19a04", "54/00000000000ffffc0294d19b0484b19b04"},
				{"east", 8, 8, 1, 0, -90, 8.5, 9.5, -180, "f710", "54/00000000000ffffc0284f19d04848f9e04", "54/00000000000ffffc0284b19e0484cf9e04"},
				{"west", 8, 8, -1, 0, 90, 8.5, 7.5, -0.00000494156, "f310", "54/00000000000ffffc0284f19c0484939d04", "54/00000000000ffffc0284b19d0484d39d04"},
				{"east", 16, 8, 1, 0, -90, 16.5, 9.5, -180, "f710", "08/0000040000008fc4f710 08/000003c000008fc4f810", "08/0000040000008fc4f910 08/000003c000008fc4fa10"},
				{"west", 15, 8, -1, 0, 90, 15.5, 7.5, -0.00000494156, "f310", "08/0000040000008fc4f410 08/000003c000008fc4f310", "08/0000040000008fc4f610 08/000003c000008fc4f510"},
				{"south", 8, 2, 0, 1, 0, 7.5, 2.5, -90, "ef10", "54/00000000000ffffc02a4f09b0494909c04", "54/00000000000ffffc02a4b09c0494d09c04"},
				{"south", 7, 8, 0, 1, 0, 6.5, 8.5, -90, "ef10", "54/00000000000ffffc0284ef9b04f48e9c04", "54/00000000000ffffc0284af9c04f4ce9c04"},
			}
			// Same-column changes have a fixed order inside a single section.
			// If the bed crosses a chunk boundary the two columns can arrive
			// in either order. Both must precede metadata on the same frame.
			assertUpdates := func(label string, left, right int32, early int, s site, seq int32, use, stop bool) {
				t.Helper()
				var pos protocol.Buffer
				pos.Double(s.exitX)
				pos.Double(-60)
				pos.Double(s.exitZ)
				for range 3 {
					pos.Double(0)
				}
				pos.Float(s.exitYaw)
				pos.Float(0)
				pos.Int(0)
				var when int32 = -1
				for i, stream := range events {
					var got, want []string
					for _, pkt := range stream {
						if when < 0 {
							when = pkt.at
						}
						if when < left || when > right || when != pkt.at {
							t.Fatalf("%s viewer %d frame %d outside %d..%d or different from %d, %v", label, i, pkt.at, left, right, when, events)
						}
						got = append(got, pkt.body)
					}
					if i < 2 && (use || stop) {
						head := protocol.EncodePosition(s.x, -60, s.z)
						if use {
							want = append(want, "02/00", "02/00")
							if i == 0 {
								want = append(want, fmt.Sprintf("08/%016x%s", head, s.repair), fmt.Sprintf("08/%016x00", protocol.EncodePosition(s.x, -59, s.z)))
							}
						}
						if stop {
							want = append(want, "02/02")
							if i == 0 {
								want = append(want, fmt.Sprintf("48/%x", pos.Bytes()))
							}
						}
						if i == 0 && left == right && early != len(want) {
							t.Fatalf("%s early %d, want %d, updates %v", label, early, len(want), got)
						}
						changes := s.occupied
						meta := fmt.Sprintf("63/0614020e0b01%016xff", head)
						if stop {
							changes = s.clear
							meta = "63/0614000e0b00ff"
						}
						blocks := strings.Fields(changes)
						if n := len(want); len(blocks) == 2 && len(got) >= n+2 {
							slices.Sort(blocks)
							slices.Sort(got[n : n+2])
						}
						want = append(want, blocks...)
						want = append(want, meta)
						if i == 1 && stop && !use {
							// The head turns after the pose. The folded case starts at
							// the preceding exit angle and has no further head change.
							want = append(want, map[string]string{"south": "53/c0", "north": "53/3f", "east": "53/80", "west": "53/ff"}[s.dir])
						}
						if i == 0 && use {
							want = append(want, fmt.Sprintf("04/%02x", seq))
						}
					}
					if !slices.Equal(got, want) {
						t.Fatalf("%s viewer %d got %v want %v", label, i, got, want)
					}
				}
			}
			run := func(s site, seq int32, use, stop, repeat bool) bool {
				t.Helper()
				label := fmt.Sprintf("%s (%d,%d) seq %d use %t stop %t", s.dir, s.x, s.z, seq, use, stop)
				events = [3][]update{}
				before := a.requestQuery(a.client.EntityID)
				if use {
					sendMenuUseBB(&combatClock{t: t, peer: a.client}, s.x, s.z, 0, seq)
				}
				if stop {
					wake()
				}
				if repeat {
					wake()
				}
				last := a.requestQuery(a.client.EntityID)
				pre := a.queryReply(before, observe(0))
				start := frame[0]
				after := a.queryReply(last, observe(0))
				end, early := frame[0], len(events[0])
				settle()
				final := a.query(a.client.EntityID, observe(0))
				if use && stop && start != end {
					return false
				}
				if start <= 0 || frame[0]-end < 2 {
					t.Fatalf("%s frames %d..%d..%d", label, start, end, frame[0])
				}
				assertUpdates(label, start, end, early, s, seq, use, stop)
				asleep := func(tag map[string]any, want bool) {
					t.Helper()
					pos, _ := tag["sleeping_pos"].([]int32)
					if want && !slices.Equal(pos, []int32{s.x, -60, s.z}) || !want && tag["sleeping_pos"] != nil {
						t.Fatalf("%s sleeping_pos %v want asleep %t", label, tag["sleeping_pos"], want)
					}
				}
				asleep(pre, stop && !use)
				asleep(after, use && !stop)
				asleep(final, use && !stop)
				if !use && !stop {
					return true
				}
				at := events[0][0].at
				timer := func(tag map[string]any, score int32) {
					t.Helper()
					n := score - at
					if stop {
						n += 100
						if n >= 110 {
							n = 0
						}
					} else if n > 100 {
						n = 100
					}
					if tag["SleepTimer"] != int16(n) {
						t.Fatalf("%s timer %v at %d after %d want %d", label, tag["SleepTimer"], score, at, n)
					}
					elapsed := score - at
					if elapsed < 0 {
						t.Fatalf("%s frame %d precedes action %d", label, score, at)
					}
					// With no client displacement the lower bed top catches the
					// third fall frame, followed by a four-frame bounce cycle.
					var vy float64
					ground := tag["OnGround"]
					wantGround := any(int8(1))
					if elapsed < 2 {
						if start == at {
							wantGround = pre["OnGround"]
						} else {
							wantGround = ground
						}
					}
					if elapsed > 0 {
						vy = -.078400002
						if !stop {
							vy = [...]float64{.000435088, -.078400002, -.155232005, .080443967}[elapsed%4]
							if elapsed >= 2 && elapsed%4 != 3 {
								wantGround = int8(0)
							}
						}
					}
					motion := entityVectorBB(t, tag, "Motion")
					if motion[0] != 0 || motion[2] != 0 || math.Abs(motion[1]-vy) > 1e-8 || ground != wantGround {
						t.Fatalf("%s elapsed %d motion %v ground %v, want vertical %g ground %v", label, elapsed, motion, ground, vy, wantGround)
					}
				}
				timer(after, end)
				timer(final, frame[0])
				if stop && repeat {
					for frame[0]-at < 12 {
						waitInventoryFrames(a, observe(0))
					}
					late := a.query(a.client.EntityID, observe(0))
					timer(late, frame[0])
				}
				x, y, z := float64(s.x)+.5, -59.3125, float64(s.z)+.5
				yaw := float32(s.yaw)
				if yaw == 180 {
					yaw = -180
				}
				if stop {
					x, y, z, yaw = s.exitX, -60, s.exitZ, s.exitYaw
				}
				for _, tag := range []map[string]any{after, final} {
					pos, _ := tag["Pos"].(nbt.List)
					rot, _ := tag["Rotation"].(nbt.List)
					if !slices.Equal(pos.Items, []any{x, y, z}) || !slices.Equal(rot.Items, []any{yaw, float32(0)}) {
						t.Fatalf("%s pos %v rotation %v want %g %g %g %g", label, pos, rot, x, y, z, yaw)
					}
				}
				return true
			}
			setup := func(s site) {
				t.Helper()
				a.command("fill 1 -60 1 18 -60 14 air")
				movingBorderReply(t, a.command(fmt.Sprintf("tp @s %g -60 %g %d 0", float64(s.x-2*s.dx)+.5, float64(s.z-2*s.dz)+.5, s.yaw)), "commands.teleport.success.location.single")
				a.command(fmt.Sprintf("setblock %d -60 %d red_bed[part=foot,facing=%s]", s.x-s.dx, s.z-s.dz, s.dir))
				a.command(fmt.Sprintf("setblock %d -60 %d red_bed[part=head,facing=%s]", s.x, s.z, s.dir))
				settle()
			}
			settle()
			run(sites[0], 0, false, false, true)
			for i, s := range sites {
				setup(s)
				run(s, int32(71+i), true, false, false)
				run(s, 0, false, true, i == 1)
			}
			last := sites[len(sites)-1]
			for try := range 6 {
				if run(last, int32(79+try), true, true, false) {
					break
				}
				if try == 5 {
					t.Fatal("no combined use and wake within one player frame")
				}
			}
			run(last, 0, false, false, true)
			movingBorderReply(t, a.command("tick unfreeze"), "commands.tick.status.running")
			setup(sites[6])
			run(sites[6], 85, true, false, false)
			run(sites[6], 0, false, true, false)
		})
	}
}
