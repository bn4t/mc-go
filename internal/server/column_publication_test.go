package server

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestColumnCrowdRoutes(t *testing.T) {
	const cx, cz = 0, 0
	for _, tc := range []struct {
		size, eligible int
		wide           bool
	}{
		{2*columnLaneSize - 1, 2*columnLaneSize - 1, false},
		{2 * columnLaneSize, 2 * columnLaneSize, true},
		{3 * columnLaneSize, 3 * columnLaneSize, true},
		{6 * columnLaneSize, 2 * columnLaneSize, true},
		{6 * columnLaneSize, 32, false},
	} {
		d := &sessionDirectory{}
		want := map[*Session]bool{}
		for i := range tc.size {
			q := &Session{id: int64(i + 1)}
			d.Store(i, q)
			if i < tc.eligible {
				publishAudienceWindow(q, [2]int{cx, cz})
				want[q] = true
			} else {
				publishAudienceWindow(q, [2]int{-41, -20})
			}
		}
		seen := map[*Session]int{}
		visit := func(q *Session) { seen[q]++ }
		crowd := d.routeColumn(cx, cz, visit)
		if (len(crowd) > 0) != tc.wide {
			t.Fatal(tc, "group size", len(crowd))
		}
		if tc.wide && len(seen) > 0 {
			t.Fatal("published a prefix before partition")
		}
		for _, q := range crowd {
			visit(q)
		}
		if len(seen) != len(want) {
			t.Fatal(tc, len(seen), len(want))
		}
		for q := range want {
			if seen[q] != 1 {
				t.Fatal(tc, q.id, seen[q])
			}
		}
	}
}

func TestColumnCrowdOrder(t *testing.T) {
	s := simulationTestServer(t)
	s.simulation.workers.start()
	defer s.simulation.workers.stop()
	d := s.dims[dimOverworld]
	p := world.Pos{X: -1, Y: -60, Z: 16}
	key := [2]int{-1, 1}
	var viewers []*Session
	for i := range 4*columnLaneSize + 3 {
		q := entityViewer(t, s, 776, fmt.Sprintf("Witness%d", i))
		viewers = append(viewers, q)
		if i%10 == 5 {
			publishAudienceWindow(q, [2]int{20, 30})
			continue
		}
		publishAudienceWindow(q, key)
		q.sent = map[[2]int]bool{key: true}
		switch i % 10 {
		case 0:
			q.dim.Store(s.dims[dimNether])
		case 1:
			q.state.Store(StateLogin)
		case 2:
			q.sent = nil
		case 3:
			for x := -2; x <= 0; x++ {
				for z := 0; z <= 2; z++ {
					q.sent[[2]int{x, z}] = true
				}
			}
		case 4:
			q.setPos(247, -60, 33, 0, 0, true)
		}
	}
	var light protocol.Buffer
	light.VarInt(-1)
	light.VarInt(1)
	light.Raw(lightUpdateBody(d, -1, 1, []int{0}, nil))
	for _, n := range []int{1, 2, 4, 0} {
		s.SimulationWorkers = n
		s.broadcastBlockStateNow(d, p, world.Stone)
		s.sendLightUpdate(d, -1, 1, []int{0}, nil)
		s.broadcastBlockStateNow(d, p, world.Air)
		for i, q := range viewers {
			got := entityPackets(t, q)
			if i%10 == 0 || i%10 == 1 || i%10 == 5 {
				if len(got) != 0 {
					t.Fatalf("%d workers ineligible %d received %d", n, i, len(got))
				}
				continue
			}
			count := 2
			if i%10 >= 6 {
				count = 3
			}
			if len(got) != count {
				t.Fatalf("%d workers viewer %d got %d want %d", n, i, len(got), count)
			}
			if count == 3 && (got[1].id != q.ids().PlayUpdateLight || !bytes.Equal(got[1].data, light.Bytes())) {
				t.Fatalf("viewer %d light changed", i)
			}
			for j, block := range []world.Block{world.Stone, world.Air} {
				profile, err := q.javaProfile()
				if err != nil {
					t.Fatal(err)
				}
				want, err := profile.encodeBlockUpdate(-1, -60, 16, block)
				sent := got[j*(count-1)]
				if err != nil || sent.id != q.ids().PlayBlockUpdateCB || !bytes.Equal(sent.data, want) {
					t.Fatalf("viewer %d update %d %v", i, j, err)
				}
			}
			if q.outBytes != 0 || q.outPackets != 0 {
				t.Fatal("unretired packet charges")
			}
		}
	}
}

func TestColumnCrowdProfiles(t *testing.T) {
	s := simulationTestServer(t)
	s.simulation.workers.start()
	defer s.simulation.workers.stop()
	d := s.dims[dimOverworld]
	viewers := make([]*Session, 4*columnLaneSize)
	for i := range viewers {
		q := entityViewer(t, s, int32(775+i%2), fmt.Sprintf("Mixed%d", i))
		publishAudienceWindow(q, [2]int{0, 0})
		viewers[i] = q
	}
	viewers[1].outPacketLimit = 1
	var calls [2]atomic.Int32
	s.broadcastProjectedBlocks(d, 0, 0, true, func(p *javaProfile) ([]byte, error) {
		i := int(p.version.Protocol) - 775
		calls[i].Add(1)
		return []byte{byte(i + 11)}, nil
	})
	s.broadcastProjectedBlocks(d, 0, 0, false, func(p *javaProfile) ([]byte, error) {
		i := int(p.version.Protocol) - 775
		calls[i].Add(1)
		if i == 0 {
			return nil, errors.New("no matching block state")
		}
		return []byte{21}, nil
	})
	if calls[0].Load() != 2 || calls[1].Load() != 2 {
		t.Fatalf("encoder calls %d %d", calls[0].Load(), calls[1].Load())
	}
	for i, q := range viewers {
		got := entityPackets(t, q)
		if len(got) == 0 || got[0].id != q.ids().PlaySectionBlocksUpdate || !bytes.Equal(got[0].data, []byte{byte(11 + i%2)}) {
			t.Fatalf("bad section at %d", i)
		}
		if i%2 == 0 || i == 1 {
			if len(got) != 1 || !q.gone() {
				t.Fatalf("failed recipient %d still active", i)
			}
		} else if q.gone() || len(got) != 2 || got[1].id != q.ids().PlayBlockUpdateCB || !bytes.Equal(got[1].data, []byte{21}) {
			t.Fatalf("lost second update %d", i)
		}
	}
}

func TestColumnCrowdChurn(t *testing.T) {
	s := simulationTestServer(t)
	s.simulation.workers.start()
	defer s.simulation.workers.stop()
	key := [2]int{0, 0}
	var viewers []*Session
	for i := range 3 * columnLaneSize {
		q := entityViewer(t, s, 776, fmt.Sprintf("Churn%d", i))
		publishAudienceWindow(q, key)
		q.sent = make(map[[2]int]bool)
		viewers = append(viewers, q)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 40 {
			for i := 0; i < len(viewers); i += 5 {
				q := viewers[i]
				q.sentMu.Lock()
				q.setDeliveredLocked(key, true)
				q.sentMu.Unlock()
				q.sentMu.Lock()
				q.setDeliveredLocked(key, false)
				q.sentMu.Unlock()
			}
		}
	})
	d := s.dims[dimOverworld]
	for range 12 {
		s.sendLightUpdate(d, 0, 0, []int{0}, nil)
		s.broadcastBlockStateNow(d, world.Pos{}, world.Stone)
	}
	wg.Wait()
	for i, q := range viewers {
		blocks := 0
		for _, packet := range entityPackets(t, q) {
			if packet.id == q.ids().PlayBlockUpdateCB {
				blocks++
			} else if packet.id != q.ids().PlayUpdateLight || i%5 != 0 {
				t.Fatal("unexpected update", i)
			}
		}
		if blocks != 12 {
			t.Fatal("lost updates", i, blocks)
		}
	}
}

// Publish a fixed number of identical edits. Time only publication.
// Check and retire every admitted packet between bounded groups.
func BenchmarkColumnPublication(b *testing.B) {
	s := New("unused")
	b.Cleanup(s.Stop)
	s.simulation.workers.start()
	defer s.simulation.workers.stop()
	d := s.dims[dimOverworld]
	players := make([]*Session, 1000)
	for i := range players {
		p := &Session{id: int64(i + 1), server: s, ver: LatestVersion(), done: make(chan struct{}), sendCh: make(chan sendPkt, 64)}
		p.dim.Store(d)
		p.state.Store(StatePlay)
		s.sessions.Store(p.id, p)
		publishAudienceWindow(p, [2]int{0, 0})
		players[i] = p
	}
	for _, workers := range []int{1, 0} {
		b.Run(fmt.Sprintf("workers%d", workers), func(b *testing.B) {
			s.SimulationWorkers = workers
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; {
				count := min(64, b.N-i)
				for range count {
					s.broadcastBlockStateNow(d, world.Pos{}, world.Stone)
				}
				b.StopTimer()
				for _, q := range players {
					if len(q.sendCh) != count {
						b.Fatal("lost edit")
					}
					for range count {
						q.retireOutbound(<-q.sendCh)
					}
				}
				i += count
				if i < b.N {
					b.StartTimer()
				}
			}
		})
	}
}
