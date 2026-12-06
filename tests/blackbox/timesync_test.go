package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Update Time parity: the once-a-second clockless tick and the /time
// set broadcast, measured against a live 26.2 server. The periodic
// sync is the world age with no clock entries (9 bytes, advancing 20
// ticks a second); /time set fans out the age with the single day
// clock (id 0) at the new day time.

// TestPeriodicTimeParity checks a sustained pair of intervals between
// clockless 9-byte syncs after the client enters Play.
func TestPeriodicTimeParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, "TickWatcher")
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var previous time.Time
			var previousAge, ageDelta int64
			var gap time.Duration
			consecutive := 0
			for {
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlayUpdateTime && len(p.Data) == 9
				})
				if err != nil {
					t.Fatalf("live clockless sync: %v, last interval %v and %d ticks", err, gap, ageDelta)
				}
				now := time.Now()
				r := protocol.NewPacketReader(p.Data)
				age, err := r.Long()
				if err != nil {
					t.Fatal(err)
				}
				if n, err := r.VarInt(); err != nil || n != 0 {
					t.Fatalf("periodic clocks = %d, error %v, want none", n, err)
				}
				if !previous.IsZero() {
					ageDelta, gap = age-previousAge, now.Sub(previous)
					if ageDelta >= 18 && ageDelta <= 22 && gap >= 800*time.Millisecond && gap <= 1500*time.Millisecond {
						consecutive++
						if consecutive == 2 {
							return
						}
					} else {
						// Join-time syncs may be queued or arrive between periodic ticks.
						consecutive = 0
					}
				}
				previous, previousAge = now, age
			}
		})
	}
}

func TestPeriodicTimeAcrossRatesParity(t *testing.T) {
	const name = "TimeCadence"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			for _, step := range []struct {
				command string
				delta   int64
				rate    float32
				frozen  bool
			}{
				{"tick rate 10", 20, 10, false},
				{"tick rate 40", 20, 40, false},
				{"tick freeze", 0, 40, true},
			} {
				t.Run(step.command, func(t *testing.T) {
					var applied bool
					for _, p := range capturePlayCommand(t, peer, step.command, server.IDPlayTickingState) {
						if p.ID == server.IDPlayTickingState {
							r := protocol.NewPacketReader(p.Data)
							rate, rateErr := r.Float()
							frozen, freezeErr := r.Bool()
							applied = applied || (rateErr == nil && freezeErr == nil && rate == step.rate && frozen == step.frozen)
						}
					}
					if !applied {
						t.Fatalf("missing tick setting after %s", step.command)
					}
					ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
					defer cancel()
					ages := make([]int64, 0, 4)
					for range 4 {
						p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
							return p.ID == server.IDPlayUpdateTime && len(p.Data) == 9
						})
						if err != nil {
							t.Fatalf("waiting for ages after %s: %v", step.command, err)
						}
						r := protocol.NewPacketReader(p.Data)
						age, ageErr := r.Long()
						n, nErr := r.VarInt()
						if ageErr != nil || nErr != nil || n != 0 || r.Remaining() != 0 {
							t.Fatalf("invalid periodic time body %x: %v / %v", p.Data, ageErr, nErr)
						}
						ages = append(ages, age)
					}
					for i := 1; i < len(ages); i++ {
						if delta := ages[i] - ages[i-1]; delta != step.delta {
							t.Fatalf("ages %v advance by %d ticks, want %d", ages, delta, step.delta)
						}
					}
				})
			}
		})
	}
}

// TestTimeSetBroadcastParity runs /time set on both servers and
// requires the broadcast to carry the single day clock at the new
// time.
func TestTimeSetBroadcastParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("ClockSetter"),
	}, nil)
	defer tg.cleanup()
	for _, tc := range []struct{ tag, addr string }{
		{"vanilla", tg.vanilla},
		{"mc-go", tg.mcgo},
	} {
		c, pr, pw := joinPlayBlackbox(t, tc.addr, "ClockSetter")
		func() {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(30 * time.Second))
			time.Sleep(2 * time.Second)
			// Drain clocked join sync and periodic ticks so the next
			// Update Time is the set broadcast.
			_ = c.SetDeadline(time.Now().Add(3 * time.Second))
			for {
				p, err := pr.ReadPacket()
				if err != nil || p.ID != server.IDPlayUpdateTime {
					break
				}
			}
			_ = c.SetDeadline(time.Now().Add(30 * time.Second))
			sendCommand(t, pw, "time set 6000")
			for i := 0; i < 60; i++ {
				p, err := pr.ReadPacket()
				if err != nil {
					t.Fatalf("%s: %v", tc.tag, err)
				}
				if p.ID != server.IDPlayUpdateTime || len(p.Data) != 20 {
					continue
				}
				r := protocol.NewPacketReader(p.Data)
				r.Long()
				n, _ := r.VarInt()
				id, _ := r.VarInt()
				tm, _ := r.VarLong()
				f, _ := r.Float()
				q, _ := r.Float()
				if n != 1 || id != 0 || tm != 6000 || f != 0 || q != 1 {
					t.Fatalf("%s: set broadcast (%d,%d,%d,%v,%v)", tc.tag, n, id, tm, f, q)
				}
				if r.Remaining() != 0 {
					t.Fatalf("%s: set trailing bytes: %d", tc.tag, r.Remaining())
				}
				return
			}
			t.Fatalf("%s: no set broadcast", tc.tag)
		}()
	}
}
