package server

import (
	"runtime"
	"sync"
)

// simulationRanges runs one simulation phase. The owner publishes all
// shared inputs before starting it. Workers own disjoint output ranges
// and cannot call back into the simulation or mutate shared state. All
// workers finish before the owner can run another action or retire input.
// Grain is the minimum number of rows to justify an additional lane.
func (s *Server) simulationRanges(rows, grain int, work func(first, last int)) {
	if rows == 0 {
		return
	}
	lanes := runtime.GOMAXPROCS(0)
	if s.SimulationWorkers > 0 {
		lanes = min(lanes, s.SimulationWorkers)
	}
	lanes = min(lanes, rows/max(grain, 1))
	if lanes <= 1 {
		work(0, rows)
		return
	}
	var wg sync.WaitGroup
	for i := 1; i < lanes; i++ {
		first, last := i*rows/lanes, (i+1)*rows/lanes
		wg.Go(func() { work(first, last) })
	}
	work(0, rows/lanes)
	wg.Wait()
}
