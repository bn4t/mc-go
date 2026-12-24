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

// The rider gets a direct seat change. The player and vehicle are
// separate trackers on the observer stream, with independent ordering.
func TestRiderShiftWireParity(t *testing.T) {
	const rider, viewer = "ShiftRider", "SeatViewer"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(rider, viewer)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			type stream struct {
				*entityReachProbe
				frame  int32
				events []string
				seated bool
			}
			a := &stream{entityReachProbe: joinBoatViewer(t, ctx, host.addr, rider, .5)}
			w := &stream{entityReachProbe: joinBoatViewer(t, ctx, host.addr, viewer, 4.5)}
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			if err := a.client.Move(.5, -60, .5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			a.query(a.client.EntityID, nil)
			a.command("scoreboard objectives add seats minecraft.custom:minecraft.play_time")
			a.command("scoreboard objectives setdisplay sidebar seats")
			var vehicle, start int32
			var landing [3]float64
			mounting := false
			read := func(m *stream) func(conformance.Packet) {
				return func(p conformance.Packet) {
					b := protocol.NewPacketReader(p.Data)
					record := func(s string) { m.events = append(m.events, fmt.Sprintf("%d:%s", m.frame-start, s)) }
					switch p.ID {
					case server.IDPlayUpdateScore:
						name, x := b.String()
						obj, y := b.String()
						value, z := b.VarInt()
						if x != nil || y != nil || z != nil {
							t.Fatal("invalid score")
						}
						if name == rider && obj == "seats" {
							if m.frame != 0 && value != m.frame+1 {
								t.Fatalf("%s frame %d after %d", m.client.Username(), value, m.frame)
							}
							m.frame = value
						}
					case server.IDPlayEntityMetadata:
						id, err := b.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == a.client.EntityID {
							record(fmt.Sprintf("flags=%x", p.Data[len(p.Data)-b.Remaining():]))
						}
					case server.LatestVersion().IDs.PlaySetPassengers:
						if seats, ok := teleportPassengerList(t, p, vehicle); ok {
							if len(seats) > 0 && seats[0] != a.client.EntityID {
								t.Fatalf("other passenger %v", seats)
							}
							m.seated = len(seats) > 0
							record(fmt.Sprintf("riding=%v", m.seated))
						}
					case server.IDPlayEntityTeleportCB, server.IDPlaySyncPos:
						id, e := b.VarInt()
						if e != nil {
							t.Fatal(e)
						}
						if p.ID == server.IDPlayEntityTeleportCB && id != a.client.EntityID {
							return
						}
						if mounting {
							// Mount setup sends the seat position before the passenger list.
							return
						}
						xyz := [3]float64{}
						for i := range xyz {
							value, err := b.Double()
							if err != nil {
								t.Fatal(err)
							}
							xyz[i] = value
						}
						motion := [3]float64{}
						for i := range motion {
							value, err := b.Double()
							if err != nil {
								t.Fatal(err)
							}
							motion[i] = value
						}
						yaw, y := b.Float()
						pitch, z := b.Float()
						if xyz != landing || yaw != 0 || pitch != 0 || y != nil || z != nil {
							t.Errorf("landing %v rotation %v %v, want %v with zero rotation", xyz, yaw, pitch, landing)
						}
						if p.ID == server.IDPlaySyncPos {
							mask, err := b.Int()
							if err != nil || mask != 0x1f8 || motion != [3]float64{} || b.Remaining() != 0 {
								t.Errorf("rider position %x", p.Data)
							}
							record("sync")
						} else {
							ground, err := b.Byte()
							if err != nil || ground > 1 || motion != [3]float64{0, -.0784000015258789, 0} || b.Remaining() != 0 {
								t.Errorf("observer position %x", p.Data)
							}
							record(fmt.Sprintf("ground=%d", ground))
						}
					}
				}
			}
			settle := func() {
				for _, m := range []*stream{a, w} {
					observe := read(m)
					m.query(a.client.EntityID, observe)
					if mounting && !m.seated {
						waitNoteUsePacket(t, ctx, m.client, "mount passenger list", func(p conformance.Packet) bool { observe(p); return m.seated })
					}
					until := m.frame + 4
					waitNoteUsePacket(t, ctx, m.client, "seat frames", func(p conformance.Packet) bool { observe(p); return m.frame >= until })
				}
			}
			reset := func() { a.events = nil; w.events = nil }
			for phase := 0; phase < 2; phase++ {
				if phase == 1 {
					a.expectAge(age)
					movingBorderReply(t, a.command("tick unfreeze"), "commands.tick.status.running")
				}
				for i, kind := range []string{"oak_boat", "minecart", "pig"} {
					tag := fmt.Sprintf("Seat%d%d", phase, i)
					x := 2.5 + float64(i)*4
					vehicle = w.spawnAt(kind, x, -60, fmt.Sprintf(`["%s"],Rotation:[0f,0f]`, tag))
					// The summoning observer can see the new vehicle a frame
					// before the rider. Require both to be tracking the same ID
					// before measuring any change to the passenger list.
					if seen := waitEntityAtBB(t, a.client, kind, x, -60, .5); seen != vehicle {
						t.Fatalf("%s rider saw %d, observer saw %d", kind, seen, vehicle)
					}
					a.frame = 0
					w.frame = 0
					landing = [][3]float64{{2.5, -60, 1.7722768119620014}, {6.5, -60, -.5}, {9.5, -60, .5}}[i]
					mount := func() {
						mounting = true
						if err := a.client.Command("ride @s mount @e[tag=" + tag + ",limit=1]"); err != nil {
							t.Fatal(err)
						}
						settle()
						mounting = false
						if !a.seated || !w.seated {
							t.Fatalf("mount %v %v", a.events, w.events)
						}
						reset()
					}
					mount()
					input := func(label string, keys ...byte) bool {
						t.Helper()
						reset()
						// Send both queries and the input without waiting between them.
						first := a.requestQuery(a.client.EntityID)
						for _, flag := range keys {
							sendChatWirePacket(t, a.client, server.IDPlayPlayerInputSB, []byte{flag})
						}
						last := a.requestQuery(a.client.EntityID)
						a.queryReply(first, read(a))
						start = a.frame
						a.queryReply(last, read(a))
						end := a.frame
						early := len(a.events)
						settle()
						t.Logf("%s %s [%d,%d] early=%d rider=%v observer=%v", kind, label, start, end, early, a.events, w.events)
						if start != end {
							return false
						}
						if early != 0 {
							t.Errorf("%s %s: %d packets before input receipt", kind, label, early)
						}
						return true
					}
					expect := func(m *stream, want ...string) {
						t.Helper()
						if !slices.Equal(m.events, want) {
							t.Errorf("%s %s %v want %v", kind, m.client.Username(), m.events, want)
						}
					}
					// Trial boundaries must land in one actor frame. Reset the
					// actual seat before retrying a split input.
					for attempt := 0; ; attempt++ {
						if attempt == 5 {
							t.Fatal("no same-frame tap")
						}
						ok := input("tap", 32, 0)
						if ok {
							expect(a, "0:flags=000000ff")
							expect(w, "0:flags=000000ff")
							if !a.seated || !w.seated {
								t.Errorf("%s tap lost seat", kind)
							}
						}
						if !a.seated {
							mount()
						}
						if ok {
							break
						}
					}
					for attempt := 0; !input("press", 32); attempt++ {
						if attempt == 4 {
							t.Fatal("no same-frame press")
						}
						input("reset", 0)
						if !a.seated {
							mount()
						}
					}
					expect(a, "0:flags=000002ff", "0:riding=false", "0:sync", "1:flags=061405ff")
					// The vehicle list can come before or after the player pair.
					// The next regular two-frame tracker gate reports support.
					want := []string{"0:flags=000002ff", "1:riding=false", "1:ground=0", "1:flags=061405ff", "2:ground=1"}
					if len(w.events) == 5 {
						if w.events[3] == "1:riding=false" {
							want[1], want[2], want[3] = want[2], want[3], want[1]
						}
						if w.events[4] == "3:ground=1" {
							want[4] = "3:ground=1"
						}
					}
					expect(w, want...)
					input("hold", 32)
					expect(a)
					expect(w)
					for attempt := 0; !input("release", 0); attempt++ {
						if attempt == 4 {
							t.Fatal("no same-frame release")
						}
						input("restore shift", 32)
					}
					for _, m := range []*stream{a, w} {
						expect(m, "0:flags=000000ff", "1:flags=061400ff")
					}
					w.command("kill @e[tag=" + tag + "]")
					if a.seated || w.seated {
						t.Fatal("still riding")
					}
				}
			}
			if a.age() <= age {
				t.Fatal("world clock did not resume")
			}
		})
	}
}
