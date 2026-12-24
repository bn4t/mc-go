//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Start just after a stationary arrow refresh. Thirty consecutive world
// ticks cross one 20-frame boundary. The next frozen refresh must send
// the remainder. If the relative delta no longer fits a signed short the
// server must send absolute position, motion and rotation in a single 0x23.
func TestProjectileSyncParity(t *testing.T) {
	runMobAirProbe(t, "Sync", func(p *mobAirProbe) {
		t := p.t
		movingBorderReply(t, p.command("scoreboard objectives add FlightTime minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar FlightTime"), "commands.scoreboard.objectives.display.set")
		for i, lane := range []struct{ name, extra string }{
			{"nogravity", "Motion:[.3d,0d,0d],NoGravity:1b"},
			{"gravity", "Motion:[.3d,.4d,0d]"},
			{"high", "Motion:[.3d,.7d,0d]"},
			{"fall", "Motion:[.3d,.25d,0d]"},
		} {
			y := float64(-33 + 5*i)
			p.spawn(lane.name, "arrow", 4, y, lane.extra)
			id := p.ids[lane.name]
			var frame, base int32
			var got []string
			var sum, first [3]int
			var absolute *flightStateBB
			observe := func(q conformance.Packet) {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlayUpdateScore:
					who, _ := r.String()
					key, _ := r.String()
					n, err := r.VarInt()
					if who == p.client.Username() && key == "FlightTime" {
						if err != nil || frame != 0 && n != frame+1 {
							t.Fatalf("%s player frames %d to %d (%v)", lane.name, frame, n, err)
						}
						frame = n
					}
				case 0x23, 0x35, 0x36, 0x38, 0x65, 0x7d:
					eid, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if eid != id {
						return
					}
					if q.ID == 0x23 {
						if absolute != nil {
							t.Fatal("duplicate position sync")
						}
						absolute = &flightStateBB{}
						for j := range absolute.pos {
							v, err := r.Double()
							if err != nil {
								t.Fatal(err)
							}
							absolute.pos[j] = v
						}
						for j := range absolute.velocity {
							v, err := r.Double()
							if err != nil {
								t.Fatal(err)
							}
							absolute.velocity[j] = v
						}
						for j := range absolute.rotation {
							v, err := r.Float()
							if err != nil {
								t.Fatal(err)
							}
							absolute.rotation[j] = v
						}
						ground, err := r.Bool()
						if err != nil || ground || r.Remaining() != 0 {
							t.Fatalf("%s malformed or grounded sync %x", lane.name, q.Data)
						}
					}
					if q.ID == 0x36 {
						var d [3]int
						for j := range d {
							v, err := r.Short()
							if err != nil {
								t.Fatal(err)
							}
							d[j] = int(v)
							sum[j] += int(v)
						}
						_, _ = r.Byte()
						_, _ = r.Byte()
						onGround, err := r.Bool()
						if err != nil || onGround || r.Remaining() != 0 {
							t.Fatalf("%s malformed or grounded movement %x", lane.name, q.Data)
						}
						if base == 0 {
							if d != [3]int{} {
								t.Fatalf("%s moved while frozen: %v", lane.name, d)
							}
							base = frame
							return
						}
						if first == [3]int{} {
							first = d
						}
						if d[0] <= 0 || d[2] != 0 {
							t.Errorf("%s unexpected displacement %v at %d", lane.name, d, frame-base)
						}
					}
					if q.ID == 0x65 {
						if _, _, _, err := r.ReadLpVec3(); err != nil || r.Remaining() != 0 {
							t.Fatalf("%s invalid velocity %x", lane.name, q.Data)
						}
					}
					got = append(got, fmt.Sprintf("%d/%02x", frame-base, q.ID))
				}
			}
			waitNoteUsePacket(t, p.ctx, p.client, "stationary arrow refresh", func(q conformance.Packet) bool { observe(q); return base > 0 })
			p.stepWatching(30, observe)
			waitNoteUsePacket(t, p.ctx, p.client, "second arrow refresh", func(q conformance.Packet) bool { observe(q); return frame >= base+43 })
			final := readFlightStateBB(t, p.query(id, nil))
			var total [3]int
			overflow := false
			for j, start := range []float64{4, y, 6.5} {
				total[j] = int(math.Floor(final.pos[j]*4096+.5)) - int(start*4096)
				delta := total[j] - first[j]
				if delta < math.MinInt16 || delta > math.MaxInt16 {
					overflow = true
				}
			}
			want := []string{"20/65", "20/36", "40/65", "40/36"}
			if lane.name == "fall" && !overflow {
				t.Error("missing overflow control")
			}
			if overflow {
				want[3] = "40/23"
				if absolute == nil || *absolute != final {
					t.Errorf("%s sync %+v, want %+v", lane.name, absolute, final)
				}
			} else if sum != total {
				t.Errorf("%s wire delta %v want %v", lane.name, sum, total)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s updates %v, want %v", lane.name, got, want)
			}
			t.Logf("%s updates %v first %v total %v", lane.name, got, first, total)
		}
	})
}
