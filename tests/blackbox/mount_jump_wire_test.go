//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const riderSaddleBB = `,equipment:{saddle:{id:"minecraft:saddle",count:1}}`
const riderAdultBB = ",Tame:1b,LastPoseTick:1L,Owner:[I;1,2,3,4]"

func runRidingJumpBB(t *testing.T, test func(*mobAirProbe)) {
	t.Helper()
	runMobAirProbe(t, "JumpEye", func(p *mobAirProbe) {
		p.command("gamemode creative")
		p.command("difficulty normal")
		enableInventoryClock(p.entityReachProbe)
		// A standing camel must have finished its transition.
		if p.start < 60 {
			p.at(60 - int(p.start))
		}
		p.command("fill 7 -61 -4 14 -61 5 stone")
		p.command("tp @s 8.5 -60 0.5 90 0")
		test(p)
	})
}

func withJumpMountBB(p *mobAirProbe, i int, kind, extra string, test func(id int32)) {
	t, c := p.t, p.client
	t.Helper()
	tag := fmt.Sprintf("rider%d", i)
	target := "@e[tag=" + tag + ",limit=1]"
	cmd := fmt.Sprintf("summon %s 10.5 -60 0.5 {Tags:[%q],NoAI:1b,NoGravity:1b,PersistenceRequired:1b%s}", kind, tag, extra)
	if err := c.Command(cmd); err != nil {
		t.Fatal(err)
	}
	id := waitEntityAtBB(t, c, kind, 10.5, -60, .5)
	p.query(id, nil)
	movingBorderReply(t, p.command("ride @s mount "+target), "commands.ride.mount.success")
	waitInventoryFrames(p.entityReachProbe, func(conformance.Packet) {})
	test(id)
	movingBorderReply(t, p.command("ride @s dismount"), "commands.ride.dismount.success")
	p.command("tp @s 8.5 -60 0.5 90 0")
	p.command("tp " + target + " 35 -58 14")
}

func sendRidingJumpBB(p *mobAirProbe, entity, action, data int32) {
	p.t.Helper()
	var b protocol.Buffer
	b.VarInt(entity)
	b.VarInt(action)
	b.VarInt(data)
	sendChatWirePacket(p.t, p.client, server.IDPlayPlayerCommandSB, b.Bytes())
}

// Match the whole registered sound except the random seed and pitch.
// Unrelated ambient sounds can land in any window.
func jumpSoundBB(t *testing.T, raw []byte) int32 {
	t.Helper()
	r := protocol.NewPacketReader(raw)
	id, err := r.VarInt()
	if err != nil {
		t.Fatal(err)
	}
	volume := float32(1)
	steady := false
	switch id {
	case 865, 536, 1027, 1489:
		volume = .4
		steady = true
	case 262, 251:
		volume = .8
	case 263, 252:
		steady = true
	case 1084, 1085, 1086, 1087, 1886, 1887, 1888, 1889:
	default:
		return 0
	}
	src, _ := r.VarInt()
	x, _ := r.Int()
	y, _ := r.Int()
	z, _ := r.Int()
	vol, _ := r.Float()
	pitch, _ := r.Float()
	_, tail := r.Long()
	wantY := int32(-480)
	if id == 263 || id == 252 {
		wantY = -476
	} // block center
	if tail != nil || r.Remaining() != 0 || src != 6 || x != 84 || y != wantY || z != 4 || vol != volume || !(pitch >= .8 && pitch <= 1.2) || steady && pitch != 1 {
		t.Fatalf("jump sound %d invalid at %d,%d,%d volume %g pitch %g: %x", id, x, y, z, vol, pitch, raw)
	}
	return id
}

func jumpEventBB(t *testing.T, id int32, q conformance.Packet) string {
	t.Helper()
	switch q.ID {
	case server.LatestVersion().IDs.PlaySound:
		if sound := jumpSoundBB(t, q.Data); sound != 0 {
			return fmt.Sprintf("sound%d", sound)
		}
	case server.IDPlayEntityMetadata:
		r := protocol.NewPacketReader(q.Data)
		who, e := r.VarInt()
		if e != nil {
			t.Fatal(e)
		}
		if who == id {
			body, _ := r.Read(r.Remaining())
			return fmt.Sprintf("%x", body)
		}
	}
	return ""
}

func TestRidingJumpWireParity(t *testing.T) {
	runRidingJumpBB(t, func(p *mobAirProbe) {
		t := p.t
		const normal = riderAdultBB + riderSaddleBB
		const silent = normal + ",Silent:1b"
		const stone = riderAdultBB + `,equipment:{saddle:{id:"minecraft:stone",count:1}}`
		const rear = "120022ff"
		const camel = "130801ff"
		const jet = "140801ff"
		for i, tc := range []struct {
			kind, tag string
			want      []string
		}{
			{"horse", normal, []string{"sound865", rear}},
			{"donkey", normal, []string{"sound536", rear}},
			{"mule", normal, []string{"sound1027", rear}},
			{"zombie_horse", normal, []string{"sound865", rear}},
			{"skeleton_horse", normal, []string{"sound865", rear}},
			{"llama", normal, nil},
			{"trader_llama", normal, nil},
			{"camel", normal, []string{"sound262", camel}},
			{"camel_husk", normal, []string{"sound251", camel}},
			{"nautilus", normal, []string{"sound1085", jet}},
			{"zombie_nautilus", normal, []string{"sound1887", jet}},
			{"pig", normal, nil},
			{"strider", normal, nil},
			{"horse", silent, []string{rear}},
			{"camel", silent, []string{camel}},
			{"nautilus", silent, []string{jet}},
			{"horse", riderAdultBB, nil},
			{"camel", riderAdultBB, nil},
			{"nautilus", riderAdultBB, nil},
			{"horse", stone, nil},
			{"camel", stone, nil},
			{"nautilus", stone, nil},
			{"horse", riderSaddleBB, []string{"sound865", "120020ff"}},
			{"horse", normal + ",Age:-700", []string{"sound865", rear}},
			{"nautilus", riderSaddleBB, nil},
			{"nautilus", normal + ",Age:-700", nil},
			{"camel", riderSaddleBB + ",LastPoseTick:-1L", nil},
			{"camel", riderSaddleBB + fmt.Sprintf(",LastPoseTick:%dL", p.start+int64(p.tick)), nil},
		} {
			t.Logf("mount %d %s %s", i, tc.kind, tc.tag)
			withJumpMountBB(p, i, tc.kind, tc.tag, func(id int32) {
				var seen []string
				watch := func(q conformance.Packet) {
					if event := jumpEventBB(t, id, q); event != "" {
						seen = append(seen, event)
					}
				}
				// The entity number is ignored. Stop never starts a jump, even
				// with a positive charge. Only the last request should get a reply.
				sendRidingJumpBB(p, -3, 3, -1)
				sendRidingJumpBB(p, -3, 3, 0)
				sendRidingJumpBB(p, -3, 4, 87)
				waitInventoryFrames(p.entityReachProbe, watch)
				if len(seen) != 0 {
					t.Fatalf("%s jumped on stop or nonpositive charge: %v", tc.kind, seen)
				}
				sendRidingJumpBB(p, -3, 3, 1)
				waitInventoryFrames(p.entityReachProbe, watch)
				if !slices.Equal(seen, tc.want) {
					t.Errorf("mount %d %s: %v, want %v", i, tc.kind, seen, tc.want)
				}
			})
		}
	})
}

// Keep the mount in a frozen world. Player frames are still visible in
// the sidebar, and a ridden living entity continues to tick with them.
func TestRidingJumpClockParity(t *testing.T) {
	runRidingJumpBB(t, func(p *mobAirProbe) {
		t, c := p.t, p.client
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
		for i, tc := range []struct {
			kind  string
			depth int
			want  []string
		}{
			{"horse", 0, []string{"0 sound865", "0 120022ff", "20 120002ff"}},
			{"camel", 0, []string{"0 sound262", "0 130801ff", "54 sound263"}},
			{"camel_husk", 0, []string{"0 sound251", "0 130801ff", "54 sound252"}},
			{"nautilus", 0, []string{"0 sound1085", "0 140801ff", "7 140800ff", "39 sound1087"}},
			{"zombie_nautilus", 0, []string{"0 sound1887", "0 140801ff", "7 140800ff", "39 sound1889"}},
			{"nautilus", 3, []string{"0 sound1084", "0 140801ff", "7 140800ff", "39 sound1086"}},
			{"zombie_nautilus", 3, []string{"0 sound1886", "0 140801ff", "7 140800ff", "39 sound1888"}},
			{"skeleton_horse", 3, []string{"0 sound1489", "0 120022ff", "20 120002ff"}},
			{"camel", 1, []string{"0 sound262", "0 130801ff", "7 130800ff", "54 sound263"}},
		} {
			t.Logf("clock %s depth %d", tc.kind, tc.depth)
			if tc.depth > 0 {
				p.command("fill 9 -60 -1 12 -58 2 air strict")
				movingBorderReply(t, p.command(fmt.Sprintf("fill 9 -60 -1 12 %d 2 water strict", -61+tc.depth)), "commands.fill.success")
			}
			withJumpMountBB(p, i, tc.kind, riderAdultBB+riderSaddleBB, func(id int32) {
				var frame int32
				var got []string
				watch := func(q conformance.Packet) bool {
					if q.ID == server.IDPlayUpdateScore {
						r := protocol.NewPacketReader(q.Data)
						who, a := r.String()
						obj, b := r.String()
						n, d := r.VarInt()
						if a != nil || b != nil || d != nil {
							t.Fatal("bad clock", q)
						}
						if who == c.Username() && obj == "ShopClock" {
							if frame != 0 && frame+1 != n {
								t.Fatalf("clock gap %d to %d", frame, n)
							}
							frame = n
						}
					}
					return frame > 0
				}
				waitNoteUsePacket(t, p.ctx, c, "mount clock", watch)
				start := frame
				sendRidingJumpBB(p, c.EntityID, 3, 82)
				var origin int32
				waitNoteUsePacket(t, p.ctx, c, "jump recovery", func(q conformance.Packet) bool {
					watch(q)
					if event := jumpEventBB(t, id, q); event != "" {
						if len(got) == 0 {
							origin = frame
						}
						got = append(got, fmt.Sprintf("%d %s", frame-origin, event))
					}
					return frame >= start+12 && (len(got) == 0 || frame >= origin+60)
				})
				if !slices.Equal(got, tc.want) {
					t.Errorf("%s depth %d: %v, want %v", tc.kind, tc.depth, got, tc.want)
				}
			})
		}
	})
}

func TestRidingJumpPassengerParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Lead", "Tail", "Watch")}, func(s *server.Server) { s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			lead := joinBoatViewer(t, ctx, host.addr, "Lead", 8.5)
			movingBorderReply(t, lead.command("tick freeze"), "commands.tick.status.frozen")
			tail := joinBoatViewer(t, ctx, host.addr, "Tail", 8.5)
			watch := joinBoatViewer(t, ctx, host.addr, "Watch", 60.5)
			enableInventoryClock(lead)
			p := &mobAirProbe{entityReachProbe: lead, start: lead.age()}
			if p.start < 60 {
				p.at(60 - int(p.start))
			}
			p.command("fill 7 -61 -4 14 -61 5 stone")
			withJumpMountBB(p, 1, "camel", riderAdultBB+riderSaddleBB, func(id int32) {
				target := "@e[tag=rider1,limit=1]"
				movingBorderReply(t, tail.command("ride @s mount "+target), "commands.ride.mount.success")
				waitInventoryFrames(tail, func(conformance.Packet) {})
				waitInventoryFrames(lead, func(conformance.Packet) {})
				var events []string
				capture := func(q conformance.Packet) {
					if event := jumpEventBB(t, id, q); event != "" {
						events = append(events, event)
					}
				}
				for turn, rider := range []*entityReachProbe{tail, lead, lead} {
					sendRidingJumpBB(&mobAirProbe{entityReachProbe: rider}, id, 3, 1<<31-1)
					waitInventoryFrames(rider, capture)
					want := [][]string{nil, {"sound262", "130801ff"}, {"sound262"}}
					if !slices.Equal(events, want[turn]) {
						t.Errorf("turn %d rider %s events %v want %v", turn, rider.client.Username(), events, want[turn])
					}
					events = nil
				}
				// Start outside tracking range with the destination column nearby.
				// Verify the first pairing after moving in, including the active dash.
				see := func(q conformance.Packet) {
					if q.ID == server.IDPlaySpawnEntity {
						r := protocol.NewPacketReader(q.Data)
						if who, err := r.VarInt(); err == nil && who == id {
							events = append(events, "spawn")
						}
					}
					if q.ID == server.IDPlayEntityMetadata {
						capture(q)
					}
				}
				watch.query(watch.client.EntityID, see)
				if len(events) > 0 {
					t.Fatalf("mount visible before arrival: %v", events)
				}
				if err := watch.client.Command("tp @s 10.5 -60 3.5"); err != nil {
					t.Fatal(err)
				}
				waitNoteUsePacket(t, ctx, watch.client, "viewer position", func(q conformance.Packet) bool {
					see(q)
					if q.ID != server.IDPlaySyncPos {
						return false
					}
					x, y, z, ok := parseSyncPos(q.Data)
					return ok && x == 10.5 && y == -60 && z == 3.5
				})
				if err := watch.client.Move(10.5, -60, 3.5, 180, 0, true); err != nil {
					t.Fatal(err)
				}
				noteUseFence(t, ctx, watch.client, "watch-near", see)
				p.stepWatching(2, func(q conformance.Packet) {})
				watch.query(watch.client.EntityID, see)
				if len(events) < 2 {
					waitNoteUsePacket(t, ctx, watch.client, "dash pairing", func(q conformance.Packet) bool { see(q); return len(events) >= 2 })
				}
				waitInventoryFrames(watch, see)
				want := []string{"spawn", "0508010903420000000f0001120002130801140201ff"}
				if !slices.Equal(events, want) {
					t.Fatalf("pairing %v want %v", events, want)
				}
				movingBorderReply(t, tail.command("ride @s dismount"), "commands.ride.dismount.success")
			})
		})
	}
}
