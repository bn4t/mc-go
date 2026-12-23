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

// Use the actor's play_time on each connection as the frame clock. A pose
// can change one tracker pass after the input flag, or stay constrained by
// the ceiling even as the flag changes.
func TestPlayerShiftMetadataWireParity(t *testing.T) {
	runPlayerShiftWire(t, false)
}

func TestInteractShiftWireParity(t *testing.T) {
	runPlayerShiftWire(t, true)
}

func runPlayerShiftWire(t *testing.T, interactions bool) {
	const actor, viewer = "ShiftActor", "ShiftObserver"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(actor, viewer)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			type stream struct {
				*entityReachProbe
				frame   int32
				changes []string
				at      []int32
				seats   [][]int32
			}
			a := &stream{entityReachProbe: joinBoatViewer(t, ctx, host.addr, actor, .5)}
			w := &stream{entityReachProbe: joinBoatViewer(t, ctx, host.addr, viewer, 4.5)}
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			var near, far, cart int32
			if interactions {
				near = w.spawnAt("cow", 2.5, -60, `["UseNear"]`)
				far = w.spawnAt("pig", 11.5, -60, `["UseFar"]`)
				cart = w.spawnAt("minecart", 3.5, -60, `["UseSeat"],Rotation:[0f,0f]`)
			}
			a.command("scoreboard objectives add shifts minecraft.custom:minecraft.play_time")
			a.command("scoreboard objectives setdisplay sidebar shifts")
			observe := func(m *stream) func(conformance.Packet) {
				return func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlayUpdateScore:
						name, x := r.String()
						objective, y := r.String()
						value, z := r.VarInt()
						if x != nil || y != nil || z != nil {
							t.Fatal("invalid score")
						}
						if name == actor && objective == "shifts" {
							if m.frame != 0 && value != m.frame+1 {
								t.Fatalf("%s frame %d after %d", m.client.Username(), value, m.frame)
							}
							m.frame = value
						}
					case server.LatestVersion().IDs.PlaySetPassengers:
						if interactions {
							if seats, ok := teleportPassengerList(t, p, cart); ok {
								m.seats = append(m.seats, seats)
							}
						}
					case server.IDPlayEntityMetadata:
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == a.client.EntityID {
							m.changes = append(m.changes, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
							m.at = append(m.at, m.frame)
						}
					}
				}
			}
			query := func(m *stream) int32 {
				m.query(a.client.EntityID, observe(m))
				return m.frame
			}
			advance := func(m *stream, until int32) {
				read := observe(m)
				if m.frame < until {
					waitNoteUsePacket(t, ctx, m.client, "actor frame", func(p conformance.Packet) bool { read(p); return m.frame >= until })
				}
			}
			settle := func() {
				for _, m := range []*stream{a, w} {
					advance(m, query(m)+4)
				}
			}
			reset := func() {
				for _, m := range []*stream{a, w} {
					m.changes = nil
					m.at = nil
				}
			}
			check := func(label string, want ...string) {
				t.Helper()
				for _, m := range []*stream{a, w} {
					t.Logf("%s %s frames %v changes %v", label, m.client.Username(), m.at, m.changes)
					if !slices.Equal(m.changes, want) {
						t.Errorf("%s %s metadata %v want %v", label, m.client.Username(), m.changes, want)
					}
					for i := 1; i < len(m.at); i++ {
						if m.at[i] != m.at[i-1]+1 {
							t.Errorf("%s %s nonconsecutive updates %v", label, m.client.Username(), m.at)
						}
					}
				}
				reset()
			}
			send := func(flags byte) { sendChatWirePacket(t, a.client, server.IDPlayPlayerInputSB, []byte{flags}) }
			input := func(flags byte, label string, want ...string) {
				t.Helper()
				send(flags)
				settle()
				check(label, want...)
			}
			settle()
			reset()
			if interactions {
				interact := func(label string, id int32, flag byte, want ...string) {
					t.Helper()
					sendShiftInteraction(t, a.client, id, flag)
					settle()
					check(label, want...)
				}
				for _, tc := range []struct {
					label string
					id    int32
				}{{"near", near}, {"missing", 2147483000}, {"far", far}} {
					interact(tc.label+" shift", tc.id, 0xff, "000002ff", "061405ff")
					interact(tc.label+" held", tc.id, 1)
					interact(tc.label+" release", tc.id, 0, "000000ff", "061400ff")
				}
				input(0x20, "shift key", "000002ff", "061405ff")
				interact("mount", cart, 0, "000000061400ff")
				for _, m := range []*stream{a, w} {
					if len(m.seats) != 1 || !slices.Equal(m.seats[0], []int32{a.client.EntityID}) {
						t.Fatalf("%s mount lists %v", m.client.Username(), m.seats)
					}
				}
				interact("shift while riding", near, 1, "000002ff", "061405ff")
				for _, m := range []*stream{a, w} {
					if len(m.seats) != 2 || len(m.seats[1]) != 0 {
						t.Fatalf("%s dismount lists %v", m.client.Username(), m.seats)
					}
				}
				a.expectAge(age)
				return
			}
			input(0x20, "press", "000002ff", "061405ff")
			input(0xff, "held")
			input(0xdf, "release", "000000ff", "061400ff")
			input(0, "idle")
			for _, tc := range []struct{ roof, pose string }{{"stone_slab[type=top]", "061405ff"}, {"stone", "061403ff"}, {"air", "061400ff"}} {
				if err := a.client.Command("setblock 0 -59 0 " + tc.roof); err != nil {
					t.Fatal(err)
				}
				settle()
				check(tc.roof, tc.pose)
				marker := "confirmed " + tc.roof
				if err := a.client.Command(fmt.Sprintf("execute if block 0 -59 0 %s run tellraw @s %q", tc.roof, marker)); err != nil {
					t.Fatal(err)
				}
				read := observe(a)
				waitNoteUsePacket(t, ctx, a.client, marker, func(p conformance.Packet) bool {
					read(p)
					return compactSaveLiteralToken(p, marker)
				})
				if tc.roof != "air" {
					input(0x20, "press under "+tc.roof, "000002ff")
					input(0, "release under "+tc.roof, "000000ff")
				}
			}
			sprint := func(action int32) {
				var b protocol.Buffer
				b.VarInt(a.client.EntityID)
				b.VarInt(action)
				b.VarInt(0)
				sendChatWirePacket(t, a.client, server.IDPlayPlayerCommandSB, b.Bytes())
			}
			startSprint, stopSprint := func() { sprint(1) }, func() { sprint(2) }
			press, release := func() { send(0x20) }, func() { send(0) }
			// Only count inputs bracketed by numbered owner replies in the
			// requested frames. A late reply makes the trial inconclusive.
			taps := func(phase string) {
				for _, hold := range []int32{0, 1} {
					valid := 0
					for attempt := 0; attempt < 9 && valid < 3; attempt++ {
						first := a.requestQuery(a.client.EntityID)
						send(0x20)
						if hold == 0 {
							send(0)
							send(0xff)
							send(0)
						}
						last := a.requestQuery(a.client.EntityID)
						a.queryReply(first, observe(a))
						start := a.frame
						a.queryReply(last, observe(a))
						press := a.frame
						release := press
						if hold == 1 {
							advance(a, start+1)
							send(0)
							release = query(a)
						}
						t.Logf("%s hold %d replies %d %d %d", phase, hold, start, press, release)
						early := len(a.changes)
						settle()
						if press != start || release != start+hold {
							reset()
							continue
						}
						valid++
						for _, m := range []*stream{a, w} {
							if len(m.at) == 0 || m.at[0] != start {
								t.Errorf("%s %s first update in frame %d, got %v", phase, m.client.Username(), start, m.at)
							}
						}
						if early != int(hold) {
							t.Errorf("%s held %d, %d updates before release receipt", phase, hold, early)
						}
						if hold == 0 {
							check(phase+" same frame", "000000ff")
						} else {
							check(phase+" adjacent frames", "000002ff", "000000061405ff", "061400ff")
						}
					}
					if valid != 3 {
						t.Fatalf("%s held %d for only %d trials", phase, hold, valid)
					}
				}
				// Sprint commands and Shift input share one metadata entry.
				// On a split trial, restore the starting keys before retrying.
				burst := func(label string, restore, actions []func(), want ...string) {
					t.Helper()
					for attempt := 0; attempt < 5; attempt++ {
						first := a.requestQuery(a.client.EntityID)
						for _, action := range actions {
							action()
						}
						last := a.requestQuery(a.client.EntityID)
						a.queryReply(first, observe(a))
						start := a.frame
						a.queryReply(last, observe(a))
						end, early := a.frame, len(a.changes)
						settle()
						if start != end {
							for _, action := range restore {
								action()
							}
							settle()
							reset()
							continue
						}
						if early != 0 {
							t.Errorf("%s %s sent %d updates before receipt", phase, label, early)
						}
						for _, m := range []*stream{a, w} {
							if len(m.at) > 0 && m.at[0] != start {
								t.Errorf("%s %s %s frames %v want start %d", phase, label, m.client.Username(), m.at, start)
							}
						}
						check(phase+" "+label, want...)
						return
					}
					t.Fatalf("%s %s never fit in one frame", phase, label)
				}
				idle := []func(){stopSprint, release}
				held := []func(){startSprint, press}
				burst("sprint tap", idle, []func(){startSprint, stopSprint}, "000000ff")
				burst("sprint restart", idle, []func(){startSprint, startSprint, stopSprint, startSprint}, "000008ff")
				burst("sprint held", []func(){startSprint}, []func(){startSprint})
				burst("sprint stop", []func(){startSprint}, []func(){stopSprint}, "000000ff")
				burst("Shift before sprint", idle, []func(){press, startSprint}, "00000aff", "061405ff")
				burst("Shift release first", held, []func(){release, stopSprint}, "000000ff", "061400ff")
				burst("sprint before Shift", idle, held, "00000aff", "061405ff")
				burst("sprint release first", held, idle, "000000ff", "061400ff")
				burst("combined tap", idle, []func(){press, startSprint, stopSprint, release}, "000000ff")
			}
			taps("frozen")
			a.expectAge(age)
			movingBorderReply(t, a.command("tick unfreeze"), "commands.tick.status.running")
			// The clock queries above consumed actor scores between phases.
			a.frame = 0
			settle()
			reset()
			taps("running")
			if a.age() <= age {
				t.Fatal("world clock did not resume")
			}
		})
	}
}
