package server

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// simulationRanges runs one simulation phase. The owner publishes all
// shared inputs before starting it. Workers own disjoint output ranges
// and cannot call back into the simulation or mutate shared state. Every
// range finishes before the owner can run another action or retire input.
// Grain is the minimum number of rows to justify an additional lane.
func (s *Server) simulationRanges(rows, grain int, work func(first, last int)) {
	if rows == 0 {
		return
	}
	lanes := min(s.simulationLanes(), rows/max(grain, 1))
	if lanes <= 1 {
		work(0, rows)
		return
	}
	if s.simulation.workers.run(rows, lanes, work) {
		return
	}
	// Standalone calls, including tests and tools that never start or
	// stop a server, must not leave any parked workers behind.
	var wg sync.WaitGroup
	for i := 1; i < lanes; i++ {
		first, last := i*rows/lanes, (i+1)*rows/lanes
		wg.Go(func() { work(first, last) })
	}
	work(0, rows/lanes)
	wg.Wait()
}

// Live servers reuse a bounded set of workers across phases. A worker
// has at most one waiting invitation. A busy worker may miss a short
// phase because the owner can claim all work that has not yet begun.
type simulationWorkers struct {
	mu      sync.Mutex
	enabled bool
	lanes   []chan *simulationPhase
	joined  sync.WaitGroup
}

func (w *simulationWorkers) start() {
	w.mu.Lock()
	w.enabled = true
	w.mu.Unlock()
}

// Shutdown excludes future startup and drains owner work first.
func (w *simulationWorkers) stop() {
	w.mu.Lock()
	w.enabled = false
	for _, c := range w.lanes {
		close(c)
	}
	w.lanes = nil
	w.mu.Unlock()
	w.joined.Wait()
}

type simulationPhase struct {
	rows, lanes int
	work        func(first, last int)
	next        atomic.Uint32
	done        sync.WaitGroup
}

// Range zero belongs to the caller. No one may access work until
// claiming an unfinished range. A delayed receiver can see a completed
// phase but cannot run it again or read its retired closure.
func (p *simulationPhase) help() {
	for {
		i := int(p.next.Add(1))
		if i >= p.lanes {
			return
		}
		p.work(i*p.rows/p.lanes, (i+1)*p.rows/p.lanes)
		p.done.Done()
	}
}

func (w *simulationWorkers) run(rows, lanes int, work func(first, last int)) bool {
	w.mu.Lock()
	if !w.enabled {
		w.mu.Unlock()
		return false
	}
	for len(w.lanes) < lanes-1 {
		c := make(chan *simulationPhase, 1)
		w.lanes = append(w.lanes, c)
		w.joined.Go(func() {
			for p := range c {
				p.help()
			}
		})
	}
	p := &simulationPhase{rows: rows, lanes: lanes, work: work}
	p.done.Add(lanes - 1)
	for _, c := range w.lanes[:lanes-1] {
		select {
		case c <- p:
		default:
		}
	}
	w.mu.Unlock()

	work(0, rows/lanes)
	p.help()
	p.done.Wait()
	// A pending invitation must not keep a world snapshot alive.
	p.work = nil
	return true
}

// simulationLanes is the most workers a phase can use.
func (s *Server) simulationLanes() int {
	lanes := runtime.GOMAXPROCS(0)
	if s.SimulationWorkers > 0 {
		lanes = min(lanes, s.SimulationWorkers)
	}
	return lanes
}
