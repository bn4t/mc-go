package server

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWaypointWorkerBackpressure(t *testing.T) {
	s := simulationTestServer(t)
	s.SimulationWorkers = 4
	s.simulationAction(func() {
		players := make([]*Session, 64)
		for i := range players {
			q := entityViewer(t, s, 776, fmt.Sprintf("Slow%d", i))
			q.active.Store(true)
			e, _ := s.entities.GetPtr(q.entityID.Load())
			e.javaPlayer = q
			players[i] = q
		}
		players[19].outPacketLimit = 2
		s.waypointTickStep()
		for i, q := range players {
			if i == 19 {
				if !q.gone() || len(q.sendCh) != 2 {
					t.Fatalf("slow receiver closed=%v queued=%d", q.gone(), len(q.sendCh))
				}
				continue
			}
			if q.gone() || len(q.sendCh) != len(players)-1 || len(q.wpConns) != len(players)-1 {
				t.Fatalf("receiver %d closed=%v queued=%d markers=%d", i, q.gone(), len(q.sendCh), len(q.wpConns))
			}
		}
	})
}

func TestSimulationRanges(t *testing.T) {
	for _, limit := range []int{1, 2, 4, 0} {
		s := &Server{SimulationWorkers: limit}
		for _, n := range []int{0, 1, 4, 15, 16, 32, 53, 101} {
			rows := make([]int, n)
			var lanes atomic.Int32
			s.simulationRanges(n, 8, func(a, b int) {
				lanes.Add(1)
				for i := a; i < b; i++ {
					rows[i]++
				}
			})
			cpu := runtime.GOMAXPROCS(0)
			if limit > 0 {
				cpu = min(cpu, limit)
			}
			expected := min(cpu, max(1, n/8))
			if n == 0 {
				expected = 0
			}
			if int(lanes.Load()) != expected {
				t.Fatalf("limit %d rows %d: %d lanes, want %d", limit, n, lanes.Load(), expected)
			}
			for i, v := range rows {
				if v != 1 {
					t.Fatalf("row %d of %d ran %d times", i, n, v)
				}
			}
		}
	}
}

// Compare the per-player immediate path to frame snapshots with one and
// multiple workers. The order among unrelated sources is map-dependent.
// Preserve all operations on each source and each receiver at every step.
func TestWaypointParallelFrame(t *testing.T) {
	run := func(workers int) []string {
		s := simulationTestServer(t)
		s.SimulationWorkers = workers
		s.ViewDistance = 4
		var trace []string
		s.simulationAction(func() {
			players := make([]*Session, 65)
			for i := range players {
				q := entityViewer(t, s, 776, fmt.Sprintf("Lane%d", i))
				q.active.Store(true)
				q.info.ViewDistance = 4
				q.setPos(float64(i%13)*32+0.5, -60, float64(i/13)*120+.5, 0, 0, true)
				e, _ := s.entities.GetPtr(q.entityID.Load())
				e.javaPlayer = q
				e.Living = false
				players[i] = q
			}
			body := func(i int) *Entity { e, _ := s.entities.GetPtr(players[i].entityID.Load()); return e }
			body(2).Passengers = []int32{body(3).ID}
			body(3).Passengers = []int32{body(4).ID}
			body(6).AttrBase = map[string]float64{"waypoint_receive_range": 70}
			players[10].gameMode = GameModeSpectator
			for step := range 5 {
				switch step {
				case 1:
					players[0].setPos(1.5, -60, .5, 0, 0, true)
					players[11].setPos(321, -60, 10, 0, 0, true)
				case 2:
					players[2].setPos(610, -60, 217, 0, 0, true)
					body(2).Passengers = nil
				case 3:
					players[6].setPos(590, -60, 240, 0, 0, true)
					players[11].wpSourceWithdrawn = true
				case 4:
					s.entities.Remove(players[11].entityID.Load())
				}
				if workers < 0 {
					s.entities.advanceWaypointSources()
					for _, r := range players {
						s.waypointUpdatePlayer(r)
					}
				} else {
					s.waypointTickStep()
				}
				for i, r := range players {
					var row []string
					for _, pkt := range entityPackets(t, r) {
						if pkt.id != r.ids().PlayWaypoint || len(pkt.data) < 18 {
							t.Fatal("bad waypoint packet", pkt.id, len(pkt.data))
						}
						row = append(row, fmt.Sprintf("%x %d %d %x", pkt.data[2:18], step, i, pkt.data))
					}
					if step == 0 && len(row) == 0 {
						t.Fatalf("empty opening for %d", i)
					}
					slices.SortStableFunc(row, func(a, b string) int { return strings.Compare(a[:32], b[:32]) })
					trace = append(trace, row...)
				}
			}
		})
		return trace
	}
	want := run(-1)
	for _, workers := range []int{1, 4} {
		got := run(workers)
		if !slices.Equal(got, want) {
			for i := 0; i < min(len(got), len(want)); i++ {
				if got[i] != want[i] {
					t.Fatalf("%d workers at %d: got %s want %s", workers, i, got[i], want[i])
				}
			}
			t.Fatalf("%d workers: %d operations want %d", workers, len(got), len(want))
		}
	}
}
