//go:build blackbox

package blackbox

import (
	"context"
	"fmt"

	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Bracket inputs with numbered replies on the driver's stream. Only
// compare bursts whose two replies share one observed play_time frame.
func TestBoatMoveFrameParity(t *testing.T) {
	const driver, watcher = "BurstDriver", "BurstWatcher"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(driver, watcher)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			a := joinBoatViewer(t, ctx, host.addr, driver, .5)
			w := joinBoatViewer(t, ctx, host.addr, watcher, -4.5)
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
				case 0x39:
					events = append(events, fmt.Sprintf("reply=%x", p.Data))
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
					events = append(events, fmt.Sprintf("%v:%v", data["Pos"], data["Rotation"]))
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
			send := func(x float64, yaw float32) {
				var b protocol.Buffer
				b.Double(x)
				b.Double(-60)
				b.Double(.5)
				b.Float(yaw)
				b.Float(0)
				b.Bool(true)
				sendChatWirePacket(t, a.client, server.IDPlayMoveVehicleSB, b.Bytes())
			}
			run := func(phase string) {
				valid := 0
				for attempt := 0; attempt < 12 && valid < 3; attempt++ {
					for _, x := range []float64{9.5, 1.5} {
						receipts, events = nil, nil
						send(x, 0)
						query(tx + 1)
						wait("reset", func() bool { return len(receipts) == 1 && frame >= receipts[0]+2 })
						if fmt.Sprint(events) != fmt.Sprintf("[{6 [%g -60 0.5]}:{5 [0 0]}]", x) {
							t.Fatalf("failed reset to %g: %v", x, events)
						}
					}
					receipts, events = nil, nil
					first := tx + 1
					query(first)
					for i, x := range []float64{7.5, 11.5, 17.5, 1.5} {
						send(x, float32(i+1)*15)
						query(first + int32(i) + 1)
					}
					wait("moves", func() bool { return len(receipts) == 5 && frame >= receipts[4]+3 })
					state := w.query(boat, func(p conformance.Packet) {
						if p.ID == 0x39 {
							t.Fatalf("watcher correction %x", p.Data)
						}
					})
					if receipts[0] != receipts[4] {
						t.Logf("split moves %v", receipts)
						continue
					}
					// The fourth position stays at 11.5. The first accepted move
					// does not grant another ten blocks until the next frame.
					const want = "[{6 [1.5 -60 0.5]}:{5 [0 0]} {6 [7.5 -60 0.5]}:{5 [15 0]} {6 [11.5 -60 0.5]}:{5 [30 0]} reply=4027000000000000c04e0000000000003fe000000000000041f0000000000000 {6 [11.5 -60 0.5]}:{5 [30 0]} {6 [1.5 -60 0.5]}:{5 [60 0]}] other={6 [1.5 -60 0.5]}"
					if got := fmt.Sprintf("%v other=%v", events, state["Pos"]); got != want {
						t.Fatalf("%s got %s want %s", phase, got, want)
					}
					valid++
				}
				if valid != 3 {
					t.Fatalf("only %d same-frame trials", valid)
				}
			}
			run("frozen")
			w.expectAge(age)
			movingBorderReply(t, w.command("tick unfreeze"), "commands.tick.status.running")
			run("running")
			if w.age() <= age {
				t.Fatal("no advance")
			}
		})
	}
}
