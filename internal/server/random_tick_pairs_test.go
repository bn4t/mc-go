package server

import "testing"

// This is the steady-state world pass for 128 separated pairs,
// view and simulation distance two. Keep login and lighting warmup
// outside the timer, but run every normal precipitation and block draw.
func BenchmarkRandomTickPairs(b *testing.B) {
	var positions [][2]float64
	for i := range 128 {
		for j := range 2 {
			positions = append(positions, [2]float64{float64((i%12-6)*160+j*16) + 8.5, float64((i/12-5)*160) + 8.5})
		}
	}
	s, d := newRandomTickDispatchFixture(b, 2, positions)
	chunks := s.randomTickTargets(d)
	if len(chunks) != 3840 {
		b.Fatal("wrong dispatch area", len(chunks))
	}
	// All unedited flat columns have the same flags. Sample the real
	// dimension once and prime every entry through the cache writer.
	flags := make([]uint8, d.sections())
	for y := range flags {
		flags[y] = s.sectionFlags(d, randSectionKey{dim: d.name, y: y})
	}
	for key := range chunks {
		for y, v := range flags {
			s.cacheSectionFlags(d, randSectionKey{dim: d.name, x: key[0], z: key[1], y: y}, v)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		s.simulationAction(func() { s.randomTickDimension(d, 3) })
	}
	b.ReportMetric(float64(len(chunks)), "chunks/op")
}
