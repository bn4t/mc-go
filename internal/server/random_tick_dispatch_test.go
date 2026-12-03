package server

import (
	"testing"

	"mc-go/internal/world"
)

func newRandomTickDispatchFixture(t testing.TB, radius int, positions [][2]float64) (*Server, *dimension) {
	t.Helper()
	s := New("unused")
	s.SimulationDistance = radius
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	for id, pos := range positions {
		sess := &Session{server: s}
		sess.px, sess.pz = pos[0], pos[1]
		sess.state.Store(StatePlay)
		s.sessions.Store(int64(id+1), sess)
	}
	return s, s.dims[dimOverworld]
}

func TestRandomTickDispatchColdScanBudget(t *testing.T) {
	s, d := newRandomTickDispatchFixture(t, 1, [][2]float64{{0.5, 0.5}})
	original := d.w
	t.Cleanup(original.Stop)
	d.w = world.NewGen(nil, 1, func(world.Pos) world.Block { return world.Air })
	chunks := s.randomTickTargets(d)
	for pass := 1; pass <= 2; pass++ {
		s.simulationAction(func() { s.randomTickDimension(d, 1) })
		warm := 0
		for chunk := range chunks {
			for section := 0; section < d.sections(); section++ {
				key := randSectionKey{dim: d.name, x: chunk[0], y: section, z: chunk[1]}
				if flags, known := s.sectionFlagsWarm(key); known {
					if flags != 0 {
						t.Fatalf("air cache %v flags %d", key, flags)
					}
					warm++
				}
			}
		}
		if want := pass * randScanBudget; warm != want {
			t.Fatalf("pass %d warmed %d sections, want %d", pass, warm, want)
		}
	}
}

// BenchmarkRandomTickDispatch samples the normal flat Overworld with four
// fixed player positions on either side of both chunk edges. Its setup warms
// the real section cache, and each operation runs precipitation and the full
// random-tick dispatch with its usual speed and simulation distance.
func BenchmarkRandomTickDispatch(b *testing.B) {
	positions := [][2]float64{{-1.5, -1.5}, {-1.5, 1.5}, {1.5, -1.5}, {1.5, 1.5}}
	s, d := newRandomTickDispatchFixture(b, 8, positions)
	chunks := s.randomTickTargets(d)
	s.simulationAction(func() {
		for chunk := range chunks {
			s.warmSectionFlags(d, chunk[0], chunk[1])
		}
	})
	b.ReportAllocs()
	for b.Loop() {
		s.simulationAction(func() { s.randomTickDimension(d, 3) })
	}
	b.ReportMetric(float64(len(chunks)), "chunks/op")
	b.ReportMetric(float64(d.sections()), "sections/chunk")
}
