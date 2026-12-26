//go:build blackbox

package blackbox

import (
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestBedStatisticsParity(t *testing.T) {
	const actor, near = "BedClock", "BedWatch"
	tg := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(actor, near)}, func(s *server.Server) { s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
			defer cancel()
			a := joinBoatViewer(t, ctx, target.addr, actor, 8.5)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			w := joinBoatViewer(t, ctx, target.addr, near, 10.5)
			a.command("gamemode survival")
			a.command("fill 4 -61 -4 14 -61 4 stone")
			a.command("tp @s 8.5 -60 0.5 0 0")
			a.command("setblock 8 -60 1 red_bed[part=foot,facing=south]")
			a.command("setblock 8 -60 2 red_bed[part=head,facing=south]")
			a.command("time set 1000")
			a.command("tick unfreeze")
			enableInventoryClock(a)
			movingBorderReply(t, a.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
			movingBorderReply(t, a.command("scoreboard objectives add RestClock minecraft.custom:minecraft.time_since_rest"), "commands.scoreboard.objectives.add.success")

			movingBorderReply(t, a.command("scoreboard objectives add BedCount minecraft.custom:minecraft.sleep_in_bed"), "commands.scoreboard.objectives.add.success")
			a.command("scoreboard players set @s BedCount 0")
			c := a.client
			clock := combatClock{t: t, peer: c}
			var frame int32
			watch := func(q conformance.Packet) {
				if q.ID == server.IDPlayUpdateScore {
					r := protocol.NewPacketReader(q.Data)
					n, _ := r.String()
					k, _ := r.String()
					v, _ := r.VarInt()
					if n == actor && k == "ShopClock" {
						frame = v
					}
				}
			}
			clock.observe = watch
			wait := func() { waitInventoryFrames(a, watch) }
			use := func(seq int32) { sendMenuUseBB(&clock, 8, 2, 0, seq) }
			stat := func(order ...int32) map[int32]int32 {
				t.Helper()
				sendChatWirePacket(t, c, server.IDPlayClientStatusSB, []byte{1})
				q, err := c.WaitPacket(ctx, func(q conformance.Packet) bool { watch(q); return q.ID == 3 })
				if err != nil {
					t.Fatal(err)
				}
				r := protocol.NewPacketReader(q.Data)
				n, err := r.VarInt()
				if err != nil || int(n) != len(order) {
					t.Fatalf("rows %d want %v, packet %x", n, order, q.Data)
				}
				var ids []int32
				values := make(map[int32]int32)
				for range n {
					cat, e1 := r.VarInt()
					key, e2 := r.VarInt()
					value, e3 := r.VarInt()
					if cat != 8 || e1 != nil || e2 != nil || e3 != nil {
						t.Fatalf("bad custom statistic %x", q.Data)
					}
					ids = append(ids, key)
					values[key] = value
				}
				if !slices.Equal(ids, order) || r.Remaining() != 0 || values[1] != values[2] || values[2] != values[3] || values[1] <= 0 {
					t.Fatalf("stats %v %v want order %v", ids, values, order)
				}
				return values
			}
			wait()
			use(70)
			wait()
			daylight := stat(4, 1, 3, 2)
			if daylight[4] != daylight[1] || clock.playerScore("BedCount") != 0 || clock.playerScore("RestClock") <= 0 {
				t.Fatalf("daytime use changed rest %v", daylight)
			}
			a.command("time set 13000")
			for i := int32(1); i <= 2; i++ {
				if i == 2 {
					movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
				}
				wait()
				use(70 + i)
				wait()
				start := stat(4, 1, 3, 60, 2)
				if start[4] != 0 || start[60] != i || clock.playerScore("RestClock") != 0 || clock.playerScore("BedCount") != int64(i) {
					t.Fatalf("sleep %d entry %v", i, start)
				}
				wait()
				asleep := stat(1, 3, 2)
				if asleep[1] <= start[1] || clock.playerScore("RestClock") != 0 {
					t.Fatalf("sleep %d after %v now %v", i, start, asleep)
				}
				// Keep the displayed play clock current through the score queries.
				wait()
				first := a.requestQuery(c.EntityID)
				var b protocol.Buffer
				b.VarInt(w.client.EntityID)
				b.VarInt(0)
				b.VarInt(-127)
				sendChatWirePacket(t, c, server.IDPlayPlayerCommandSB, b.Bytes())
				last := a.requestQuery(c.EntityID)
				pre := a.queryReply(first, watch)
				left := frame
				post := a.queryReply(last, watch)
				right := frame
				wait()
				awake := stat(4, 1, 3, 2)
				if pre["sleeping_pos"] == nil || post["sleeping_pos"] != nil || awake[4] < frame-right || awake[4] > frame-left || awake[4] <= 0 || clock.playerScore("RestClock") < int64(awake[4]) {
					t.Fatalf("wake %d at %d..%d now %d stats %v", i, left, right, frame, awake)
				}
			}
		})
	}
}
