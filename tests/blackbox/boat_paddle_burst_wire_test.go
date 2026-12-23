//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Bracket inputs with numbered replies on the driver's stream. Only
// compare bursts whose two replies share one observed play_time frame.
func TestBoatPaddleBurstWireParity(t *testing.T) {
	const driver, watcher = "BurstDriver", "BurstWatcher"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(driver, watcher)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			a := joinBoatViewer(t, ctx, host.addr, driver, .5)
			w := joinBoatViewer(t, ctx, host.addr, watcher, 4.5)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			a.command("scoreboard objectives add strokes minecraft.custom:minecraft.play_time")
			a.command("scoreboard objectives setdisplay sidebar strokes")
			boat := summonTeleportBoat(t, ctx, w.client, [3]float64{1.5, -60, .5})
			movingBorderReply(t, a.command("ride @s mount @e[tag=TeleportBoat,limit=1]"), "commands.ride.mount.success")
			waitTeleportPassengers(t, ctx, w.client, boat, []int32{a.client.EntityID}, nil)
			var frame, tx int32
			var events []string
			var receipts []int32
			read := func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlayEntityMetadata:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id == boat {
						events = append(events, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
					}
				case server.IDPlayUpdateScore:
					who, x := r.String()
					obj, y := r.String()
					n, z := r.VarInt()
					if x != nil || y != nil || z != nil {
						t.Fatal("invalid score")
					}
					if who == driver && obj == "strokes" {
						if frame != 0 && n != frame+1 {
							t.Fatalf("frame %d after %d", n, frame)
						}
						frame = n
					}
				case server.IDPlayTagQueryCB:
					id, err := r.VarInt()
					tag, e := nbt.ReadUnnamed(pktReader{r})
					data, ok := tag.(map[string]any)
					if err != nil || e != nil || !ok || data["NoGravity"] != int8(1) || r.Remaining() != 0 || id != tx+1 {
						t.Fatalf("receipt %d after %d: %x", id, tx, p.Data)
					}
					tx = id
					receipts = append(receipts, frame)
					events = append(events, "ack")
				}
			}
			wait := func(label string, done func() bool) {
				t.Helper()
				waitNoteUsePacket(t, ctx, a.client, label, func(p conformance.Packet) bool { read(p); return done() })
			}
			wait("admitted driver", func() bool { return frame > 0 })
			start := frame
			wait("settled boat", func() bool { return frame >= start+5 })
			query := func(id int32) {
				var q protocol.Buffer
				q.VarInt(id)
				q.VarInt(boat)
				sendChatWirePacket(t, a.client, server.IDPlayEntityTagQuerySB, q.Bytes())
			}
			w.query(boat, nil)
			run := func(phase string) {
				for _, tc := range []struct {
					label   string
					packets [][2]byte
					want    string
				}{
					{"left returns to rest", [][2]byte{{1, 0}, {0, 0}}, "0b0800ff"},
					{"both return to rest", [][2]byte{{0, 1}, {1, 0}, {0, 0}}, "0b08000c0800ff"},
				} {
					valid := 0
					for attempt := 0; attempt < 8 && valid < 3; attempt++ {
						receipts = nil
						events = nil
						first := tx + 1
						query(first)
						for _, p := range tc.packets {
							sendChatWirePacket(t, a.client, server.IDPlayPaddleBoatSB, p[:])
						}
						query(first + 1)
						wait(tc.label, func() bool { return len(receipts) == 2 && frame >= receipts[1]+4 })
						var seen []string
						w.query(boat, func(p conformance.Packet) {
							if p.ID != server.IDPlayEntityMetadata {
								return
							}
							r := protocol.NewPacketReader(p.Data)
							id, err := r.VarInt()
							if err != nil {
								t.Fatal(err)
							}
							if id == boat {
								seen = append(seen, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
							}
						})
						t.Logf("%s %s frames=%v events=%v observer=%v", phase, tc.label, receipts, events, seen)
						if receipts[0] != receipts[1] {
							continue
						}
						valid++
						if !slices.Equal(seen, []string{tc.want}) {
							t.Errorf("%s observer %v want %s", tc.label, seen, tc.want)
						}
						if !slices.Equal(events, []string{"ack", "ack", tc.want}) {
							t.Errorf("%s events %v, want one %s after both replies", tc.label, events, tc.want)
						}
					}
					if valid != 3 {
						t.Fatalf("%s observed %d same-frame trials", tc.label, valid)
					}
				}
			}
			run("frozen")
			w.expectAge(age)
			movingBorderReply(t, w.command("tick unfreeze"), "commands.tick.status.running")
			run("running")
			if w.age() <= age {
				t.Fatal("world clock did not resume")
			}
		})
	}
}
