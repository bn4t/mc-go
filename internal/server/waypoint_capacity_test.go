package server

import (
	"fmt"
	"math"
	"testing"
)

// BenchmarkWaypointFrame exercises only the simultaneous locator-bar
// phase. Positions and packets are real, with no sockets or terrain.
func BenchmarkWaypointFrame(b *testing.B) {
	for _, n := range []int{128, 512, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := New("unused")
			b.Cleanup(func() {
				for _, d := range s.dims {
					d.w.Stop()
				}
			})
			s.ViewDistance = 4
			players := make([]*Session, n)
			width := int(math.Ceil(math.Sqrt(float64(n))))
			for i := range players {
				q := &Session{
					id: s.nextID.Add(1), server: s, ver: LatestVersion(), done: make(chan struct{}),
					sendCh: make(chan sendPkt, n+16), info: clientInfo{ViewDistance: 4},
				}
				name := fmt.Sprintf("Mark%04d", i)
				q.java = q
				q.setIdentity(name, offlineUUID(name))
				q.dim.Store(s.dims[dimOverworld])
				q.state.Store(StatePlay)
				q.active.Store(true)
				q.spawned.Store(true)
				s.track(q)
				e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: q.getUUID(), javaPlayer: q})
				q.setEntityID(e.ID)
				players[i] = q
			}
			step := 0
			frame := func() int {
				for i, q := range players {
					phase := float64(step)*.125 + float64(i)
					q.setPos(float64(i%width*32)+1.25*math.Sin(phase), -60, float64(i/width*32)+1.25*math.Cos(phase), 0, 0, true)
				}
				s.waypointTickStep()
				packets := 0
				for i, q := range players {
					if q.gone() || len(q.wpConns) != n-1 {
						b.Fatalf("receiver %d markers %d, want %d", i, len(q.wpConns), n-1)
					}
					packets += len(q.sendCh)
					for len(q.sendCh) > 0 {
						q.retireOutbound(<-q.sendCh)
					}
				}
				step++
				return packets
			}
			if got := frame(); got != n*(n-1) {
				b.Fatalf("opening %d, want %d", got, n*(n-1))
			}
			var updates int64
			b.ReportAllocs()
			for b.Loop() {
				updates += int64(frame())
			}
			if updates == 0 {
				b.Fatal("no marker updates")
			}
			b.ReportMetric(float64(updates)/float64(b.N), "packets/op")
		})
	}
}
