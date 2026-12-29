package server

import "testing"

// BenchmarkColdFlatWindow prepares the facts and lighting of one untouched
// radius-2 window, as a teleport to unvisited flat terrain does.
func BenchmarkColdFlatWindow(b *testing.B) {
	s := New("127.0.0.1:0")
	b.Cleanup(func() { s.Stop() })
	d := s.dims[dimOverworld]
	b.ReportAllocs()
	n := 0
	for b.Loop() {
		n++
		target := joinPreparationTarget{dimension: d, cx: 64 * (n % 512), cz: 64 * (n / 512), radius: 2, skylight: true}
		plan := buildJoinPreparationPlan(target)
		s.simulationAction(func() {
			for _, key := range plan.facts {
				s.warmSectionFlags(d, key[0], key[1])
			}
			d.lightMu.Lock()
			for _, key := range plan.light {
				ensureSkyChunk(d, key[0], key[1])
			}
			d.lightMu.Unlock()
		})
	}
}
