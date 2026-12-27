package server

import (
	"math/rand/v2"
	"testing"

	"mc-go/internal/world"
)

func TestScheduledCoverageMatchesAreas(t *testing.T) {
	r := rand.New(rand.NewPCG(0x776, 26))
	dims := []string{dimOverworld, dimNether, dimEnd}
	var a scheduledAdmissions
	chunks := make(map[scheduledChunk]bool)
	for i := 0; i < 160; i++ {
		p := scheduledArea{dim: dims[i%3], x: r.IntN(512) - 256, z: r.IntN(512) - 256, radius: i % 34}
		a.loading = append(a.loading, p)
		for _, dx := range []int{-p.radius - 1, -p.radius, 0, p.radius, p.radius + 1} {
			for _, dz := range []int{-p.radius - 1, -p.radius, 0, p.radius, p.radius + 1} {
				chunks[scheduledChunk{dim: p.dim, x: p.x + dx, z: p.z + dz}] = true
			}
		}
		p.radius = (i * 3) % 34
		a.simulation = append(a.simulation, p)
	}
	// Loading and simulation can have different witnesses.
	a.loading = append(a.loading, scheduledArea{dim: dimEnd, x: 1024, z: -32, radius: 31})
	a.simulation = append(a.simulation, scheduledArea{dim: dimEnd, x: 1088, z: -32, radius: 33})
	edge := scheduledChunk{dim: dimEnd, x: 1055, z: -32}
	chunks[edge] = false
	for i := 0; i < 10000; i++ {
		chunks[scheduledChunk{dim: dims[i%3], x: r.IntN(640) - 320, z: r.IntN(640) - 320}] = i%2 != 0
	}
	for _, workers := range []int{1, 2, 4} {
		s := &Server{SimulationWorkers: workers}
		s.coverScheduledChunks(chunks, a)
		if !chunks[edge] {
			t.Fatal("separate tickets did not meet")
		}
		for c, got := range chunks {
			want := scheduledContains(a.loading, c) && scheduledContains(a.simulation, c)
			if got != want {
				t.Fatalf("workers=%d chunk=%+v got=%t want=%t", workers, c, got, want)
			}
			chunks[c] = !got
		}
	}
	t.Logf("checked %d chunks on three worker settings", len(chunks))
}

func TestScheduledDispatchFirstDue(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.ViewDistance, s.SimulationDistance = 2, 2
	p := placeSession(t, s, "Scheduled", 8, -60, 8)
	p.active.Store(true)
	p.spawned.Store(true)
	for i := range 2 {
		s.ticks.schedule(schedKey{dim: dimOverworld, pos: world.Pos{X: 8 + 160*i, Y: -60, Z: 8}, kind: tickBlock, block: "stone_button"}, 5)
	}
	step := func(now int64) []schedKey {
		s.clock.mu.Lock()
		s.clock.count = now
		s.clock.mu.Unlock()
		defer s.ticks.finishBlockTicks()
		return s.ticks.pollEligible(now, s.scheduledDispatchOwned())
	}
	if got := step(4); len(got) != 0 || s.ticks.pending() != 2 {
		t.Fatalf("early %v", got)
	}
	if got := step(5); len(got) != 1 || got[0].pos.X != 8 {
		t.Fatalf("wrong deadline %v", got)
	}
	if got := step(6); len(got) != 0 || s.ticks.pending() != 1 {
		t.Fatalf("far %v", got)
	}
	p.setPos(168, -60, 8, 0, 0, true)
	if got := step(7); len(got) != 1 || got[0].pos.X != 168 || s.ticks.pending() != 0 {
		t.Fatalf("overdue %v", got)
	}
}

func BenchmarkScheduledCoverage(b *testing.B) {
	var a scheduledAdmissions
	chunks := map[scheduledChunk]bool{}
	for i := range 1000 {
		x, z := 8*(i%40)-160, 8*(i/40)-100
		area := scheduledArea{dim: dimOverworld, x: x, z: z, radius: 5}
		a.loading = append(a.loading, area)
		area.radius = 3
		a.simulation = append(a.simulation, area)
		for j := range 8 {
			chunks[scheduledChunk{dim: dimOverworld, x: x + j, z: z}] = false
		}
	}
	s := &Server{}
	for _, name := range []string{"scan", "tiles"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if name == "scan" {
					for c := range chunks {
						chunks[c] = scheduledContains(a.loading, c) && scheduledContains(a.simulation, c)
					}
				} else {
					s.coverScheduledChunks(chunks, a)
				}
			}
		})
	}
}

func BenchmarkScheduledEmpty(b *testing.B) {
	s, _ := newRandomTickDispatchFixture(b, 2, make([][2]float64, 1000))
	s.sessions.Range(func(_, v any) bool {
		q := v.(*Session)
		q.active.Store(true)
		q.spawned.Store(true)
		return true
	})
	if a := s.scheduledAdmissionsOwned(); len(a.loading) != 1000 {
		b.Fatal(len(a.loading))
	}
	for _, name := range []string{"admissions", "dispatch"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if name == "admissions" {
					s.scheduledAdmissionsOwned()
				} else {
					s.scheduledDispatchOwned()
				}
			}
		})
	}
}
