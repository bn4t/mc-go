package server

import (
	"bytes"
	"mc-go/internal/protocol"
	"testing"
)

func repeatedLightChecks(q *Session, cx, cz int) bool {
	if !q.chunkSeen(cx, cz) {
		return false
	}
	for dx := -1; dx <= 1; dx++ {
		for dz := -1; dz <= 1; dz++ {
			if (dx != 0 || dz != 0) && !q.chunkSeen(cx+dx, cz+dz) {
				return true
			}
		}
	}
	return false
}
func TestLightEdgeVisibility(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.ViewDistance = 8
	q := &Session{server: s}
	for _, v := range []byte{0, 4, 32} {
		q.info.ViewDistance = v
		for _, p := range [][2]float64{{-.01, -16.01}, {-16, 0}, {64.5, 48}} {
			q.setPos(p[0], -60, p[1], 0, 0, true)
			x, z := chunkCenterAt(p[0], p[1])
			dist := q.viewRadius(s.currentViewDistance())
			for _, offset := range [][2]int{{0, 0}, {dist, 0}, {-dist - 1, 0}, {dist + 2, -1}, {-dist, dist}} {
				cx, cz := x+offset[0], z+offset[1]
				q.queued = map[[2]int]bool{{cx, cz}: true}
				q.sent = make(map[[2]int]bool, 9)
				for mask := range 512 {
					for i := range 9 {
						q.sent[[2]int{cx + i/3 - 1, cz + i%3 - 1}] = mask&(1<<i) != 0
					}
					if got, want := q.observesLightEdge(cx, cz), repeatedLightChecks(q, cx, cz); got != want {
						t.Fatalf("view=%d pos=%v column=(%d,%d) mask=%09b got=%t want=%t", v, p, cx, cz, mask, got, want)
					}
				}
			}
		}
	}
}
func TestLightEdgeFanout(t *testing.T) {
	s := simulationTestServer(t)
	const cx, cz = -1, 1
	d := s.dims[dimOverworld]
	var want protocol.Buffer
	want.VarInt(cx)
	want.VarInt(cz)
	want.Raw(lightUpdateBody(d, cx, cz, []int{0}, nil))
	var viewers []*Session
	for i, name := range []string{"EdgeOne", "EdgeTwo", "Queued", "Interior", "Moved", "Nether", "Inactive"} {
		q := entityViewer(t, s, 776, name)
		viewers = append(viewers, q)
		q.queued = map[[2]int]bool{{cx, cz}: true}
		q.sent = map[[2]int]bool{{cx, cz}: true}
		switch i {
		case 2:
			q.sent = nil
		case 3:
			for x := cx - 1; x <= cx+1; x++ {
				for z := cz - 1; z <= cz+1; z++ {
					q.sent[[2]int{x, z}] = true
				}
			}
		case 4:
			q.setPos(900, -60, 700, 0, 0, true)
		case 5:
			q.dim.Store(s.dims[dimNether])
		case 6:
			q.state.Store(StateLogin)
		}
	}
	s.sendLightUpdate(d, cx, cz, nil, nil)
	s.sendLightUpdate(d, cx, cz, []int{0}, nil)
	for i, q := range viewers {
		got := entityPackets(t, q)
		if i < 2 {
			if len(got) != 1 || got[0].id != q.ids().PlayUpdateLight || !bytes.Equal(got[0].data, want.Bytes()) {
				t.Fatalf("bad light update at %d", i)
			}
		} else if len(got) != 0 {
			t.Fatalf("unexpected update at %d", i)
		}
	}
}

func BenchmarkLightBorder(b *testing.B) {
	s := New("unused")
	b.Cleanup(s.Stop)
	q := &Session{server: s, sent: make(map[[2]int]bool)}
	for i := range 9 {
		q.sent[[2]int{i/3 - 1, i%3 - 1}] = true
	}
	for _, fn := range []struct {
		name string
		edge func(*Session, int, int) bool
	}{
		{"repeated", repeatedLightChecks}, {"shared", (*Session).observesLightEdge},
	} {
		b.Run(fn.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if fn.edge(q, 0, 0) {
					b.Fatal("interior")
				}
			}
		})
	}
}
