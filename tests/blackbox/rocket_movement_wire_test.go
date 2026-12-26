//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"mc-go/internal/nbt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRocketFlightPacketsParity(t *testing.T) {
	runMobAirProbe(t, "BoostView", func(p *mobAirProbe) {
		t := p.t
		// A single world step moves the rockets. Connection frames then
		// run through at least one tracker interval without extra travel.
		expected := map[string][5]string{
			"coast": {"36/04000200ff000e0300", "36/04000200ff001a0600", "36/04000200ff00240800", "36/04000200ff002b0a00", "36/04000200ff00310c00"},
			"draft": {
				"65/299376cb2a3a 36/049a02a4feda0e0400",
				"65/41a9756b347a 36/054a0348fead1a0700",
				"65/a1c273d53eb6 36/061503ebfe7b240a00",
				"65/d1df720148f2 36/06ff048ffe402b0d00",
				"65/69016fe7532f 36/080c0534fdfd310f00",
			},
			"vertical": {
				"65/f9ff7fff1705 36/000001710000000c00",
				"65/f9ff7fff2145 36/000002140000001700",
				"65/f9ff7fff2b81 36/000002b80000001f00",
				"65/f9ff7fff35bd 36/0000035d0000002500",
				"65/f9ff7fff3ffd 36/000004000000002b00",
			},
			"still": {"38/47df00", "38/38e600", "38/2deb00", "38/24ef00", "38/1df200"},
		}
		// Eight positive blocks exceed the signed relative coordinate range.
		// The fourth step takes the still-live rocket past the viewer's cap.
		var far [5]string
		for i := range 3 {
			var b protocol.Buffer
			for _, v := range []float64{2.5, -38, 14.5 + 8*float64(i), 0, 0, 8} {
				b.Double(v)
			}
			b.Float(0)
			b.Float(0)
			b.Bool(false)
			far[i] = fmt.Sprintf("23/%x", b.Bytes())
		}
		far[3] = "remove"
		expected["far"] = far
		kinds := []string{"coast", "draft", "vertical", "far", "still"}
		names := map[int32]string{}
		for i, name := range kinds {
			extra := []string{"ShotAtAngle:1b,Motion:[.25d,.125d,-.0625d]", "Motion:[.25d,.125d,-.0625d]", "Motion:[0d,0.05d,0d]", "ShotAtAngle:1b,Motion:[0d,0d,8d]", "ShotAtAngle:1b,Rotation:[125f,-57f]"}[i]
			p.spawn(name, "firework_rocket", 2.5, float64(-53+i*5), "LifeTime:900,Silent:1b,"+extra)
			names[p.ids[name]] = name
		}
		movingBorderReply(t, p.command("scoreboard objectives add FlightTime minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar FlightTime"), "commands.scoreboard.objectives.display.set")
		var frame int32
		events := map[string][]string{}
		capture := func(q conformance.Packet) {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlayUpdateScore:
				who, _ := r.String()
				obj, _ := r.String()
				n, _ := r.VarInt()
				if who == p.client.Username() && obj == "FlightTime" {
					if frame != 0 && n != frame+1 {
						t.Fatalf("missed score %d to %d", frame, n)
					}
					frame = n
				}
			case server.IDPlayRemoveEntity:
				n, err := r.VarInt()
				if err != nil || n < 0 || int(n) > r.Remaining() {
					t.Fatalf("bad removal %x", q.Data)
				}
				for range n {
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if name := names[id]; name != "" {
						events[name] = append(events[name], "remove")
					}
				}
				if r.Remaining() != 0 {
					t.Fatalf("trailing removal %x", q.Data)
				}
			case 0x23, 0x35, 0x36, 0x38, 0x53, 0x65, 0x7d:
				id, e := r.VarInt()
				if e != nil {
					t.Fatal(e)
				}
				if name := names[id]; name != "" {
					body := q.Data[len(q.Data)-r.Remaining():]
					events[name] = append(events[name], fmt.Sprintf("%02x/%x", q.ID, body))
				}
			}
		}
		for step := 0; step <= 5; step++ {
			if step > 0 {
				p.stepWatching(1, capture)
			}
			if frame == 0 {
				waitNoteUsePacket(t, p.ctx, p.client, "flight age", func(q conformance.Packet) bool { capture(q); return frame > 0 })
			}
			endpoint := frame + 13
			waitNoteUsePacket(t, p.ctx, p.client, "flight refresh", func(q conformance.Packet) bool { capture(q); return frame >= endpoint })
			for _, k := range kinds {
				d := p.query(p.ids[k], capture)
				if d["Life"] != int32(step) {
					t.Fatalf("%s step %d, age %v", k, step, d["Life"])
				}
				if k == "far" && entityVectorBB(t, d, "Pos") != [3]float64{2.5, -38, 6.5 + 8*float64(step)} {
					t.Fatalf("far step %d position %v", step, d["Pos"])
				}
			}
			noteUseFence(t, p.ctx, p.client, fmt.Sprintf("flight%d", step), capture)

			for _, k := range kinds {
				var got []string
				for _, packet := range events[k] {
					// The independent 60-frame refresh can coincide with the still
					// rocket's rotation, combining it with a zero displacement.
					if packet == "35/00000000000000" {
						continue
					}
					if k == "still" && strings.HasPrefix(packet, "36/000000000000") {
						packet = "38/" + packet[15:]
					}
					got = append(got, packet)
				}
				want := ""
				if step > 0 {
					want = expected[k][step-1]
				}
				if strings.Join(got, " ") != want {
					t.Fatalf("%s step %d frames %v, want %q", k, step, events[k], want)
				}
			}
			clear(events)
		}
	})
}
func TestBoostRocketTrackerParity(t *testing.T) {
	const pilot, observer = "FlightTrack", "FlightTrail"
	hosts := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(pilot, observer)}, func(s *server.Server) { s.ViewDistance = 3; s.SimulationDistance = 3 })
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			d := joinBoatViewer(t, ctx, host.addr, pilot, 8.5)
			viewer := joinBoatViewer(t, ctx, host.addr, observer, 5.5)
			c := d.client
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			d.command("gamemode survival")
			d.command("gamerule minecraft:fall_damage false")
			d.command("fill 1 -61 -2 26 -61 7 stone")
			d.command("fill 1 -60 -2 26 -46 7 air")
			p := &mobAirProbe{entityReachProbe: d, start: d.age()}
			enableInventoryClock(d)
			clock := &combatClock{t: t, peer: c, age: p.start}
			clock.command("item replace entity @s armor.chest with elytra", "commands.item.entity.set.success.single")
			clock.command("item replace entity @s weapon.mainhand with firework_rocket[fireworks={flight_duration:3}]", "commands.item.entity.set.success.single")
			clock.command("tp @s 8.5 -60 0.5 -90 0", "commands.teleport.success.location.single")
			move := func(x, y float64, yaw, pitch float32, ground bool) {
				if err := c.Move(x, y, .5, yaw, pitch, ground); err != nil {
					t.Fatal(err)
				}
			}
			move(8.5, -60, -90, 0, true)
			clock.waitPlayerFrames("ShopClock", 2)
			move(8.5, -54, -90, 0, false)
			sendRidingJumpBB(p, c.EntityID, 6, 0)
			clock.waitPlayerFrames("ShopClock", 3)
			if state := d.query(c.EntityID, nil); state["FallFlying"] != int8(1) {
				t.Fatalf("missing glide %v", state["FallFlying"])
			}
			var use protocol.Buffer
			use.VarInt(0)
			use.VarInt(31)
			use.Float(-90)
			use.Float(0)
			sendChatWirePacket(t, c, server.IDPlayUseItemSB, use.Bytes())
			id := waitEntityAtBB(t, c, "firework_rocket", 8.5, -54, .5)
			if other := waitEntityAtBB(t, viewer.client, "firework_rocket", 8.5, -54, .5); id != other {
				t.Fatalf("rocket %d, viewer %d", id, other)
			}
			clock.extra = []int32{0x23, 0x35, 0x36, 0x38, 0x53, 0x65, 0x7d}
			var streams [2][]string
			watch := func(who int) func(conformance.Packet) {
				return func(q conformance.Packet) {
					switch q.ID {
					case 0x23, 0x35, 0x36, 0x38, 0x53, 0x65, 0x7d:
						r := protocol.NewPacketReader(q.Data)
						eid, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if eid == id {
							streams[who] = append(streams[who], fmt.Sprintf("%02x/%x", q.ID, q.Data[len(q.Data)-r.Remaining():]))
						}
					}
				}
			}
			clock.observe = watch(0)
			// Player frames still act on the pilot's momentum between frozen
			// steps. Use the rocket's live state for packet fields that depend on
			// that momentum. Pin the hand positions and update form separately.
			positions := [...][3]float64{
				{8.5, -54, .5},
				{8.58680310845375, -54, .9924075901508331},
				{10.83680310845375, -52.5, .9924075901508331},
				{19.257600754499435, -51, .5868031084537506},
				{20.463233590126038, -51, .909563809633255},
				{24.58680310845375, -51, .9924075901508331},
			}
			var previous [2]byte
			for i, leg := range []struct {
				x, y       float64
				yaw, pitch float32
			}{
				{8.5, -54, -90, 0},
				{8.5, -54, -90, 0},
				{10.75, -52.5, -90, -25},
				{19.75, -51, 0, 15},
				{20.75, -51, -45, 0},
				{24.5, -51, -90, -5},
			} {
				if i > 0 {
					move(leg.x, leg.y, leg.yaw, leg.pitch, false)
					if pos := entityVectorBB(t, d.query(c.EntityID, watch(0)), "Pos"); pos != [3]float64{leg.x, leg.y, .5} {
						t.Fatalf("leg %d position %v", i, pos)
					}
					p.stepWatching(1, watch(0))
					clock.age++
				}
				clock.waitPlayerFrames("ShopClock", 14)
				if pos := d.query(c.EntityID, watch(0)); pos["FallFlying"] != int8(1) {
					t.Fatalf("lost flight %d", i)
				}
				state := d.query(id, watch(0))
				other := viewer.query(id, watch(1))
				pos := positions[i]
				if state["Life"] != int32(i) || other["Life"] != int32(i) || entityVectorBB(t, state, "Pos") != pos || entityVectorBB(t, other, "Pos") != pos {
					t.Fatalf("leg %d ages %v/%v, positions %v/%v, want %v", i, state["Life"], other["Life"], state["Pos"], other["Pos"], pos)
				}
				v := entityVectorBB(t, state, "Motion")
				if otherV := entityVectorBB(t, other, "Motion"); otherV != v || math.Abs(v[0]) >= 3 || math.Abs(v[1]) >= 3 || math.Abs(v[2]) >= 3 {
					t.Fatalf("leg %d motion %v/%v", i, v, otherV)
				}
				rot, ok := state["Rotation"].(nbt.List)
				if !ok || rot.Elem != nbt.TagFloat || len(rot.Items) != 2 {
					t.Fatalf("leg %d angles %v", i, rot)
				}
				angles := [2]float32{rot.Items[0].(float32), rot.Items[1].(float32)}
				var packed [2]byte
				for axis, value := range angles {
					if math.IsNaN(float64(value)) || math.Abs(float64(value)) > 360 {
						t.Fatalf("leg %d angles %v", i, angles)
					}
					packed[axis] = byte(int(math.Floor(float64(value * 256 / 360))))
				}
				var want []string
				if i != 0 {
					want = append(want, fmt.Sprintf("65/%x", lpVec3(v[0], v[1], v[2])))
					var buf protocol.Buffer
					packet := 0x35
					if i == 3 {
						// This move exceeds the positive limit of the relative X field.
						packet = 0x23
						for _, coord := range pos {
							buf.Double(coord)
						}
						for _, speed := range v {
							buf.Double(speed)
						}
						buf.Float(angles[0])
						buf.Float(angles[1])
					} else {
						fixed := func(x float64) int { return int(math.Floor(x*4096 + .5)) }
						for axis, x := range pos {
							delta := fixed(x) - fixed(positions[i-1][axis])
							if delta < math.MinInt16 || delta > math.MaxInt16 {
								t.Fatalf("leg %d relative displacement %d", i, delta)
							}
							buf.Short(int16(delta))
						}
						if previous != packed {
							packet = 0x36
							buf.Byte(packed[0])
							buf.Byte(packed[1])
						}
					}
					buf.Bool(false)
					want = append(want, fmt.Sprintf("%02x/%x", packet, buf.Bytes()))
				}
				for j, stream := range streams {
					// The periodic stationary update has an independent frame phase.
					got := slices.DeleteFunc(stream, func(v string) bool { return v == "35/00000000000000" })
					if !slices.Equal(got, want) {
						t.Fatalf("leg %d viewer %d got %v, want %v for angles %v motion %v", i, j, got, want, angles, v)
					}
				}
				previous = packed
				clear(streams[:])
			}
			d.expectAge(p.start + int64(p.tick))
		})
	}
}
