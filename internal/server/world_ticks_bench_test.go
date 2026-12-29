package server

import (
	"fmt"
	"math"
	"testing"

	"mc-go/internal/world"
)

func setupWorldTicksBenchServer(b *testing.B, n, spacing, viewDist int, setDelivered bool) (*Server, []*Session, []*Entity) {
	b.Helper()
	s := New("unused")
	s.MaxPlayers = n + 16
	s.ViewDistance = viewDist
	s.SimulationDistance = viewDist
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	players := make([]*Session, n)
	bodies := make([]*Entity, n)
	cols := int(math.Ceil(math.Sqrt(float64(n))))
	s.simulationAction(func() {
		for i := range n {
			x := float64((i%cols)*spacing) + 8.5
			z := float64((i/cols)*spacing) + 8.5
			name := fmt.Sprintf("WT%04d", i)
			q := newBenchSession(s, name, x, -60, z, viewDist, setDelivered)
			e := s.entities.Spawn(&Entity{
				Type:       EntityTypePlayer,
				UUID:       q.getUUID(),
				Dim:        dimOverworld,
				X:          x,
				Y:          -60,
				Z:          z,
				Grounded:   true,
				javaPlayer: q,
			})
			q.setEntityID(e.ID)
			q.spawned.Store(true)
			q.loaded.Store(true)
			q.active.Store(true)
			players[i] = q
			bodies[i] = e
		}
		for i, q := range players {
			s.refreshIndexedPairs(q, bodies[i])
		}
		for _, q := range players {
			for len(q.sendCh) > 0 {
				q.retireOutbound(<-q.sendCh)
			}
		}
		s.preparePlayerTerrain(players)
	})
	return s, players, bodies
}

func newBenchSession(s *Server, name string, x, y, z float64, viewDist int, useDelivered bool) *Session {
	q := &Session{
		server: s,
		id:     s.nextID.Add(1),
		ver:    LatestVersion(),
		done:   make(chan struct{}),
		info:   clientInfo{Locale: "en_us", MainHand: 1, ViewDistance: byte(viewDist)},
		sent:   make(map[[2]int]bool),
		queued: make(map[[2]int]bool),
	}
	q.java, q.core = q, s
	q.initOutbound()
	q.setIdentity(name, offlineUUID(name))
	q.dim.Store(s.dims[dimOverworld])
	q.initSurvival()
	q.state.Store(StatePlay)
	q.setPos(x, y, z, 0, 0, true)
	cx, cz := chunkCenterAt(x, z)
	edge := viewDist + 1
	q.sentMu.Lock()
	for dx := -edge; dx <= edge; dx++ {
		for dz := -edge; dz <= edge; dz++ {
			if chunkInWindow(viewDist, dx, dz) {
				k := [2]int{cx + dx, cz + dz}
				if useDelivered {
					q.setDeliveredLocked(k, true)
				} else {
					q.sent[k] = true
				}
				q.queued[k] = true
			}
		}
	}
	q.sentMu.Unlock()
	s.sessions.Store(q.id, q)
	return q
}

func BenchmarkRefreshIndexedPairs(b *testing.B) {
	for _, tc := range []struct {
		name         string
		setDelivered bool
	}{
		{"DeliveredHints", true},
		{"SentMapOnly", false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s, players, bodies := setupWorldTicksBenchServer(b, 1000, 16, 4, tc.setDelivered)
			b.ReportAllocs()
			b.ResetTimer()
			s.simulationAction(func() {
				for step := 0; step < b.N; step++ {
					for i, q := range players {
						if !s.refreshIndexedPairs(q, bodies[i]) {
							b.Fatal("expected indexed path")
						}
					}
				}
			})
		})
	}
}

func BenchmarkRandomTickDimension(b *testing.B) {
	s, players, _ := setupWorldTicksBenchServer(b, 1000, 16, 4, true)
	d := s.dims[dimOverworld]
	// Warm all section flags so we measure steady-state randomTickDimension.
	s.simulationAction(func() {
		chunks := s.randomTickTargets(d)
		for ck := range chunks {
			s.warmSectionFlags(d, ck[0], ck[1])
		}
	})
	_ = players
	b.ReportAllocs()
	b.ResetTimer()
	s.simulationAction(func() {
		for step := 0; step < b.N; step++ {
			s.randomTickStep()
		}
	})
}

func BenchmarkPlayerFluidTickStep(b *testing.B) {
	s, players, _ := setupWorldTicksBenchServer(b, 1000, 16, 4, true)
	// Simulate moving players so berryBushCanHurt(lastDelta) is true.
	for _, q := range players {
		q.lastDelta = [3]float64{0.1, 0, 0.1}
	}
	b.ReportAllocs()
	b.ResetTimer()
	s.simulationAction(func() {
		for step := 0; step < b.N; step++ {
			s.playerFluidTickStep()
		}
	})
}

func BenchmarkEntityInsideStep(b *testing.B) {
	s, _, _ := setupWorldTicksBenchServer(b, 1000, 16, 4, true)
	_ = world.Air
	b.ReportAllocs()
	b.ResetTimer()
	s.simulationAction(func() {
		for step := 0; step < b.N; step++ {
			s.entityInsideStep()
		}
	})
}
