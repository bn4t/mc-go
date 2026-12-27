package server

import (
	"maps"
	"math"
	"math/rand/v2"
	"testing"
)

// Build a new mathematical union independently of the alternating marks.
// Count different centers only, even if several players are stacked.
func referenceTickTargets(s *Server, d *dimension) map[[2]int]uint16 {
	centers := map[[2]int]bool{}
	s.sessions.Range(func(_, v any) bool {
		q := v.(*Session)
		if q.state.Load() == StatePlay && q.dimName() == d.name {
			x, _, z, _, _, _ := q.Pos()
			centers[[2]int{int(math.Floor(x / 16)), int(math.Floor(z / 16))}] = true
		}
		return true
	})
	targets := map[[2]int]uint16{}
	r := s.currentSimulationDistance()
	for c := range centers {
		for i := -r; i <= r; i++ {
			for j := -r; j <= r; j++ {
				targets[[2]int{c[0] + i, c[1] + j}]++
			}
		}
	}
	return targets
}

func TestRandomTickAreaTransitions(t *testing.T) {
	s, d := newRandomTickDispatchFixture(t, 2, nil)
	q := &Session{server: s}
	q.state.Store(StatePlay)
	q.setPos(-1024.25, -60, -768.25, 0, 0, true)
	s.sessions.Store(1, q)
	require := func() {
		t.Helper()
		for _, dim := range s.dims {
			got, want := s.randomTickTargets(dim), referenceTickTargets(s, dim)
			if !maps.EqualFunc(got, want, func(active activeTickColumn, expected uint16) bool { return active.centers == expected }) {
				t.Fatalf("wrong union in %s got %d want %d", dim.name, len(got), len(want))
			}
		}
	}
	require()
	if d.randomArea.chunks[[2]int{-67, -51}].centers != 1 || d.randomArea.chunks[[2]int{-62, -46}].centers != 0 {
		t.Fatal("wrong negative fractional center")
	}
	for i := 2; i < 49; i++ {
		p := &Session{server: s}
		p.state.Store(StatePlay)
		p.setPos(-1032.75, 100, -771.5, 0, 0, false)
		s.sessions.Store(i, p)
	}
	require()
	if len(d.randomArea.centers) != 1 || len(d.randomArea.chunks) != 25 {
		t.Fatal("stacked players expanded the area")
	}
	q.setPos(-1024, -60, -768, 0, 0, true)
	require()
	if d.randomArea.chunks[[2]int{-65, -49}].centers != 2 {
		t.Fatal("overlap count")
	}
	q.dim.Store(s.dims[dimNether])
	require()
	q.state.Store(StateLogin)
	require()
	q.state.Store(StatePlay)
	s.SetSimulationDistance(32)
	require()
	s.SetSimulationDistance(1)
	require()
	for i := 1; i < 49; i++ {
		s.sessions.Delete(i)
	}
	require()
	for _, dim := range s.dims {
		if dim.randomArea.chunks != nil || dim.randomArea.centers != nil {
			t.Fatal("idle area retained")
		}
	}
}

func TestRandomTickAreaChurn(t *testing.T) {
	s, _ := newRandomTickDispatchFixture(t, 3, nil)
	rng := rand.New(rand.NewPCG(314, 159))
	var players [64]*Session
	for i := range players {
		players[i] = &Session{server: s}
		players[i].state.Store(StatePlay)
		s.sessions.Store(i, players[i])
	}
	dims := []*dimension{s.dims[dimOverworld], s.dims[dimNether], s.dims[dimEnd]}
	for pass := range 100 {
		if pass%17 == 0 {
			s.SetSimulationDistance(2 + rng.IntN(5))
		}
		for range 8 {
			i := rng.IntN(len(players))
			q := players[i]
			switch rng.IntN(8) {
			case 0:
				s.sessions.Delete(i)
			case 1:
				s.sessions.Store(i, q)
			case 2:
				q.dim.Store(dims[rng.IntN(len(dims))])
			case 3:
				q.state.Store(StateLogin)
			case 4:
				q.state.Store(StatePlay)
			default:
				q.setPos(float64(rng.IntN(256)-128)-.5, 60, float64(rng.IntN(128)-64)-.125, 0, 0, true)
			}
		}
		for _, d := range dims {
			got, want := s.randomTickTargets(d), referenceTickTargets(s, d)
			if !maps.EqualFunc(got, want, func(active activeTickColumn, expected uint16) bool { return active.centers == expected }) {
				t.Fatalf("pass=%d dim=%s got %d want %d", pass, d.name, len(got), len(want))
			}
		}
	}
}

func TestRandomTickAreaRelease(t *testing.T) {
	positions := make([][2]float64, 320)
	for i := range positions {
		positions[i] = [2]float64{float64(i * 160), .25}
	}
	s, d := newRandomTickDispatchFixture(t, 2, positions)
	if got := len(s.randomTickTargets(d)); got != 25*len(positions) {
		t.Fatal(got)
	}
	for i := 1; i < len(positions); i++ {
		s.sessions.Delete(int64(i + 1))
	}
	if len(s.randomTickTargets(d)) != 25 || d.randomArea.peakChunks != 25 || d.randomArea.peakCenters != 1 {
		t.Fatal("large union retained")
	}
	s.gameRules["minecraft:random_tick_speed"] = "0"
	s.randomTickStep()
	if d.randomArea.chunks != nil || d.randomArea.centers != nil {
		t.Fatal("disabled tick area retained")
	}
}

func BenchmarkRandomTickArea(b *testing.B) {
	positions := make([][2]float64, 1000)
	for i := range positions {
		positions[i] = [2]float64{float64(i%32*32) - .25, float64(i/32*32) - .5}
	}
	s, d := newRandomTickDispatchFixture(b, 8, positions)
	want := len(referenceTickTargets(s, d))
	s.randomTickTargets(d)
	for _, sample := range []struct {
		name    string
		targets func() int
	}{
		{"rebuilt", func() int { return len(referenceTickTargets(s, d)) }}, {"reused", func() int { return len(s.randomTickTargets(d)) }},
	} {
		b.Run(sample.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if got := sample.targets(); got != want {
					b.Fatal(got, want)
				}
			}
		})
	}
}
