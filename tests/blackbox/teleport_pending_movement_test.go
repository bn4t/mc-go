//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The controller can wait for player frames without reading or
// acknowledging a position correction on the actor connection.
func TestTeleportPendingMovementParity(t *testing.T) {
	const actor, control = "FlightAck", "AckTower"
	hosts := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{"ops.json": opsJSONFor(actor, control)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			p := joinBoatViewer(t, ctx, host.addr, actor, 8.5)
			w := joinBoatViewer(t, ctx, host.addr, control, 4.5)
			c := p.client
			movingBorderReply(t, w.command("tick freeze"), "commands.tick.status.frozen")
			age := w.age()
			w.command("gamerule minecraft:natural_health_regeneration false")
			w.command("fill 1 -61 -1 15 -61 12 stone")
			w.command("fill 1 -60 -1 15 -40 12 air")
			w.command("gamemode survival " + actor)
			enableInventoryClock(w)
			clock := &combatClock{t: t, peer: w.client, age: age}
			clock.waitPlayerFrames("ShopClock", 65)
			next := int32(3) // login, then the initial placement on the runway
			for i, test := range []struct {
				kind  int32
				delay int64
			}{
				{0, 0}, {server.IDPlayMovePosSB, 0}, {server.IDPlayMovePosRotSB, 0}, {server.IDPlayMoveRotSB, 0}, {server.IDPlayMoveStatusSB, 0},
				{server.IDPlayMovePosRotSB, 8}, {server.IDPlayMovePosRotSB, 25}, {0, 25}, {server.IDPlayMoveRotSB, 25},
				{server.IDPlayMoveVehicleSB, 25}, {server.IDPlayMoveStatusSB, 25}, {server.IDPlayMovePosSB, 25},
			} {
				w.command("tp " + actor + " 8.5 -48 8.5 -90 5")
				if test.delay > 0 {
					clock.waitPlayerFrames("ShopClock", test.delay)
				}
				var b protocol.Buffer
				switch test.kind {
				case server.IDPlayMovePosSB, server.IDPlayMovePosRotSB, server.IDPlayMoveVehicleSB:
					b.Double(8.5)
					b.Double(-60)
					b.Double(8.5)
				}
				switch test.kind {
				case server.IDPlayMovePosRotSB, server.IDPlayMoveRotSB, server.IDPlayMoveVehicleSB:
					b.Float(437)
					b.Float(125)
				}
				b.Bool(true)
				if test.kind != 0 {
					sendChatWirePacket(t, c, test.kind, b.Bytes())
				}
				// The actor queues the stale claim and the query before reading a
				// single response. PlayClient acknowledges position packets on read.
				var count int
				watch := func(q conformance.Packet) {
					switch q.ID {
					case server.IDPlaySyncPos:
						var want protocol.Buffer
						want.VarInt(next)
						for _, v := range []float64{8.5, -48, 8.5, 0, 0, 0} {
							want.Double(v)
						}
						want.Float(-90)
						want.Float(5)
						want.Int(0)
						if !bytes.Equal(q.Data, want.Bytes()) {
							t.Fatalf("case %d sync %d: %x, want %x", i, count, q.Data, want.Bytes())
						}
						count++
						next++
					case server.IDPlayDamageEvent, server.IDPlaySetHealth:
						t.Fatalf("case %d stale movement changed health: %#x %x", i, q.ID, q.Data)
					}
				}
				check := func(stage string, x float64, yaw, pitch float32) {
					t.Helper()
					d := p.query(c.EntityID, watch)
					pos := entityVectorBB(t, d, "Pos")
					rot := nbt.List{Elem: nbt.TagFloat, Items: []any{yaw, pitch}}
					if pos != [3]float64{x, -48, 8.5} || !reflect.DeepEqual(d["Rotation"], rot) || d["fall_distance"] != float64(0) || d["Health"] != float32(20) || (test.delay > 0 && d["OnGround"] != int8(0)) {
						t.Fatalf("case %d %s: pos %v rotation %v ground %v distance %v health %v", i, stage, pos, d["Rotation"], d["OnGround"], d["fall_distance"], d["Health"])
					}
				}
				yaw, pitch := float32(-90), float32(5)
				if test.kind == server.IDPlayMovePosRotSB || test.kind == server.IDPlayMoveRotSB {
					yaw, pitch = 77, 90
				}
				check("before confirmation", 8.5, yaw, pitch)
				check("after confirmation", 8.5, yaw, pitch)
				if err := c.Move(9.5, -48, 8.5, 60, 20, false); err != nil {
					t.Fatal(err)
				}
				check("accepted move", 9.5, 60, 20)
				want := 1
				if test.delay > 20 && test.kind != 0 {
					want++
				}
				if count != want {
					t.Fatalf("case %d received %d syncs, want %d", i, count, want)
				}
			}
			w.expectAge(age)
		})
	}
}
