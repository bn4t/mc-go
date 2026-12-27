package server

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

// No receiver runs until after both phases. The first invitation is
// still queued, and the second send must not wait for space.
func TestSimulationPhaseDelayedWorker(t *testing.T) {
	c := make(chan *simulationPhase, 1)
	pool := simulationWorkers{enabled: true, lanes: []chan *simulationPhase{c}}
	defer pool.stop()
	for round := range 2 {
		var got [19]int
		if !pool.run(len(got), 2, func(a, b int) {
			for i := a; i < b; i++ {
				got[i]++
			}
		}) {
			t.Fatal("no dispatch")
		}
		for i, v := range got {
			if v != 1 {
				t.Fatalf("round %d row %d ran %d times", round, i, v)
			}
		}
	}
	p := <-c
	if p.work != nil {
		t.Fatal("queued phase retained its inputs")
	}
	p.help()
}

// Block each range while checking all lanes started. No late writes
// are allowed after publication, even if the next phase uses fewer CPUs.
func TestSimulationPhaseWorkers(t *testing.T) {
	before := runtime.GOMAXPROCS(4)
	defer runtime.GOMAXPROCS(before)
	s := &Server{SimulationWorkers: 3}
	pool := &s.simulation.workers
	pool.start()
	defer pool.stop()
	var first chan *simulationPhase
	for _, lanes := range []int{3, 2, 3} {
		s.SimulationWorkers = lanes
		ready := make(chan [2]int, lanes)
		gate := make(chan struct{})
		release := sync.OnceFunc(func() { close(gate) })
		defer release()
		done := make(chan struct{})
		var values [73]int
		go func() {
			s.simulationRanges(len(values), 9, func(a, b int) {
				ready <- [2]int{a, b}
				<-gate
				for j := a; j < b; j++ {
					values[j]++
				}
			})
			close(done)
		}()
		timeout := time.NewTimer(4 * time.Second)
		for i := range lanes {
			select {
			case <-ready:
			case <-timeout.C:
				t.Fatalf("started %d of %d", i, lanes)
			}
		}
		timeout.Stop()
		select {
		case <-done:
			t.Fatal("retired a live phase")
		default:
		}
		release()
		<-done
		for i, v := range values {
			if v != 1 {
				t.Fatalf("row %d ran %d times", i, v)
			}
		}
		if len(pool.lanes) != 2 {
			t.Fatalf("got %d helpers", len(pool.lanes))
		}
		if first == nil {
			first = pool.lanes[0]
		} else if first != pool.lanes[0] {
			t.Fatal("replaced existing worker")
		}
	}
	for step := range 500 {
		rows := 17 + step%97
		results := make([]int, rows)
		s.simulationRanges(rows, 4, func(a, b int) {
			for i := a; i < b; i++ {
				results[i]++
			}
		})
		for i, v := range results {
			if v != 1 {
				t.Fatalf("step %d row %d ran %d times", step, i, v)
			}
			results[i] = -1
		}
	}
}

func TestSimulationWorkerLifecycle(t *testing.T) {
	s := New("unused")
	defer s.Stop()
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	pool := &s.simulation.workers
	var active []chan *simulationPhase
	s.simulationAction(func() {
		if !pool.run(64, 3, func(a, b int) {}) {
			t.Fatal("runtime workers not enabled")
		}
		active = append(active, pool.lanes...)
	})
	s.Stop()
	if len(active) < 2 || len(pool.lanes) != 0 || pool.enabled {
		t.Fatal("worker lifecycle")
	}
	for _, c := range active {
		select {
		case _, ok := <-c:
			if ok {
				t.Fatal("stale work after shutdown")
			}
		default:
			t.Fatal("worker still waiting")
		}
	}
	if pool.run(64, 3, func(a, b int) { t.Fatal("restarted worker") }) {
		t.Fatal("dispatch after stop")
	}
}

func BenchmarkSimulationWorkers(b *testing.B) {
	for _, live := range []bool{false, true} {
		name := "temporary"
		if live {
			name = "shared"
		}
		b.Run(name, func(b *testing.B) {
			s := &Server{}
			if live {
				s.simulation.workers.start()
				defer s.simulation.workers.stop()
			}
			rows := make([]uint64, 512)
			work := func(first, last int) {
				for i := first; i < last; i++ {
					rows[i] = rows[i]*2862933555777941757 + uint64(i+1)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				s.simulationRanges(len(rows), 64, work)
			}
			for _, v := range rows {
				if v == 0 {
					b.Fatal("missed row")
				}
			}
		})
	}
}
