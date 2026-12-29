package server

import (
	"fmt"
	"testing"

	"mc-go/internal/world"
)

func newFrameHotBenchServer(b *testing.B, n int) (*Server, []*Session) {
	b.Helper()
	w := world.New(nil, 8)
	b.Cleanup(w.Stop)
	s := &Server{
		entities:          NewManager(),
		dims:              map[string]*dimension{dimOverworld: testOverworld(w)},
		SimulationWorkers: 4,
	}
	players := make([]*Session, n)
	for i := range n {
		x := float64((i%32)*16) + 0.5
		z := float64((i/32)*16) + 0.5
		y := float64(-60)
		q := &Session{
			id:     int64(i + 1),
			server: s,
			ver:    LatestVersion(),
		}
		q.name = fmt.Sprintf("bench_%d", i)
		q.state.Store(StatePlay)
		q.active.Store(true)
		q.spawned.Store(true)
		q.dim.Store(s.dims[dimOverworld])
		q.setPos(x, y, z, 0, 0, true)
		e := s.entities.Spawn(&Entity{
			Type:       mustEntityType("player"),
			Dim:        dimOverworld,
			X:          x,
			Y:          y,
			Z:          z,
			javaPlayer: q,
		})
		q.setEntityID(e.ID)
		s.sessions.Store(q.id, q)
		players[i] = q
	}
	return s, players
}

func BenchmarkTickPlayerStatsAndHealth1000(b *testing.B) {
	for _, withObj := range []bool{false, true} {
		name := "no_objectives"
		if withObj {
			name = "with_unrelated_objective"
		}
		b.Run(name, func(b *testing.B) {
			s, players := newFrameHotBenchServer(b, 1000)
			if withObj {
				s.runScoreboard("bench_0", []string{"objectives", "add", "score", "dummy"})
			}
			// Warm initial stats allocation so we measure steady-state ticks.
			for _, q := range players {
				s.tickPlayerStatsAndHealth(q, false)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				for _, q := range players {
					s.tickPlayerStatsAndHealth(q, false)
				}
			}
		})
	}
}

func BenchmarkAwardMoveStats1000(b *testing.B) {
	s, players := newFrameHotBenchServer(b, 1000)
	s.preparePlayerTerrain(players)
	for _, q := range players {
		x, y, z, _, _, _ := q.Pos()
		s.awardMoveStats(q, x, y, z, x+0.2, y, z, true)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, q := range players {
			x, y, z, _, _, _ := q.Pos()
			s.awardMoveStats(q, x, y, z, x+0.2, y, z, true)
		}
	}
}

func BenchmarkPortalTickStep1000(b *testing.B) {
	s, players := newFrameHotBenchServer(b, 1000)
	s.preparePlayerTerrain(players)
	s.portalTickStep()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		s.portalTickStep()
	}
}

func BenchmarkUpdatePlayerPose1000(b *testing.B) {
	s, players := newFrameHotBenchServer(b, 1000)
	s.preparePlayerTerrain(players)
	for _, q := range players {
		s.updatePlayerPose(q)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, q := range players {
			s.updatePlayerPose(q)
		}
	}
}

func BenchmarkPreparePlayerTerrain1000_Steady(b *testing.B) {
	s, players := newFrameHotBenchServer(b, 1000)
	s.preparePlayerTerrain(players)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		s.preparePlayerTerrain(players)
	}
}

func BenchmarkPreparePlayerTerrain1000_Walk(b *testing.B) {
	s, players := newFrameHotBenchServer(b, 1000)
	s.preparePlayerTerrain(players)
	step := 0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		step++
		dx := float64(step & 1023)
		for i, q := range players {
			x := float64((i%32)*16) + 0.5 + dx
			z := float64((i/32)*16) + 0.5
			q.setPos(x, -60, z, 0, 0, true)
		}
		s.preparePlayerTerrain(players)
	}
}

func BenchmarkFrostWalkerStep1000(b *testing.B) {
	for _, tc := range []struct {
		name  string
		boots ItemStack
	}{
		{"empty_boots", ItemStack{}},
		{"enchanted_no_frost", ItemStack{ID: world.ItemIDs["diamond_boots"], Count: 1, Ench: "protection:4,feather_falling:4,unbreaking:3"}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s, players := newFrameHotBenchServer(b, 1000)
			for _, q := range players {
				q.invMu.Lock()
				q.inv[slotArmorStart+3] = tc.boots
				q.invMu.Unlock()
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				for _, q := range players {
					x, y, z, _, _, _ := q.Pos()
					s.frostWalkerStep(q, x, y, z, true)
				}
			}
		})
	}
}

func BenchmarkFireLocation1000(b *testing.B) {
	s, players := newFrameHotBenchServer(b, 1000)
	// Warm once so the initial plains biome criterion is already earned (steady state).
	for _, q := range players {
		s.fireLocation(q)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, q := range players {
			s.fireLocation(q)
		}
	}
}
