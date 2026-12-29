package server

import (
	"fmt"
	"math"
	"testing"

	"mc-go/internal/world"
)

func flushHotBenchmarkServer(b *testing.B, n, view, spacing int) (*Server, []*Session) {
	b.Helper()
	s := New("unused")
	s.ViewDistance, s.SimulationDistance, s.MaxPlayers = view, view, n
	s.ticking.Store(true)
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})

	cols := int(math.Ceil(math.Sqrt(float64(n))))
	players := make([]*Session, n)
	s.simulationAction(func() {
		for i := range players {
			name := fmt.Sprintf("Flush%05d", i)
			q := &Session{
				id:     s.nextID.Add(1),
				server: s,
				ver:    LatestVersion(),
				done:   make(chan struct{}),
				info:   clientInfo{Locale: "en_us", MainHand: 1, ViewDistance: byte(view)},
			}
			q.java, q.core = q, s
			q.initOutbound()
			q.setIdentity(name, offlineUUID(name))
			q.dim.Store(s.dims[dimOverworld])
			q.initSurvival()
			q.state.Store(StatePlay)
			s.track(q)
			if err := s.reservePlayerOwned(b.Context(), &q.playerRecord); err != nil {
				b.Fatal(name, err)
			}
			x := float64((i%cols)*spacing) + 0.5
			z := float64((i/cols)*spacing) + 0.5
			q.setPos(x, -60, z, 0, 0, true)
			q.centerX, q.centerZ = chunkCenterAt(x, z)
			q.centerSet = true
			q.liveTarget = joinPreparationTarget{
				dimension:   q.dimension(),
				cx:          q.centerX,
				cz:          q.centerZ,
				radius:      view,
				incarnation: q.ID(),
			}
			q.liveTargetSet = true
			q.sentMu.Lock()
			q.queued = make(map[[2]int]bool)
			q.sent = make(map[[2]int]bool)
			var fresh [][2]int
			edge := view + 1
			for dx := -edge; dx <= edge; dx++ {
				for dz := -edge; dz <= edge; dz++ {
					if chunkInWindow(view, dx, dz) {
						k := [2]int{q.centerX + dx, q.centerZ + dz}
						q.sent[k] = true
						q.queued[k] = true
						fresh = append(fresh, k)
					}
				}
			}
			q.opened = true
			q.desiredChunkRate = 25
			q.chunkQuota = 25
			q.burst = burstBatches
			q.publishColumnsLocked(fresh)
			q.sentMu.Unlock()

			e := s.entities.Spawn(&Entity{
				Type:       EntityTypePlayer,
				UUID:       q.getUUID(),
				Dim:        dimOverworld,
				X:          x,
				Y:          -60,
				Z:          z,
				javaPlayer: q,
			})
			q.setEntityID(e.ID)
			s.commitPlayerAdmissionOwned(&q.playerRecord)
			q.spawned.Store(true)
			q.loaded.Store(true)
			q.teleportAck.Store(-1)
			players[i] = q
		}
		// Prime lastSect / lastTrackSect so idle tracking ticks start steady.
		s.entityTrackStep()
		for _, q := range players {
			drainOutboundBench(q)
		}
	})
	return s, players
}

func drainOutboundBench(q *Session) {
	for len(q.sendCh) > 0 {
		pkt := <-q.sendCh
		q.retireOutbound(pkt)
	}
}

func BenchmarkBlockChangesFlush1000PlayersIdle(b *testing.B) {
	s, _ := flushHotBenchmarkServer(b, 1000, 4, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s.blockChangesFlushStep()
	}
}

func BenchmarkBlockChangesFlush1000PlayersSparse(b *testing.B) {
	s, players := flushHotBenchmarkServer(b, 1000, 4, 16)
	d := s.dims[dimOverworld]
	positions := []world.Pos{
		{X: 16, Y: -60, Z: 16},
		{X: 160, Y: -60, Z: 160},
		{X: 320, Y: -60, Z: 320},
		{X: 480, Y: -60, Z: 480},
	}
	stone := world.Stone
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		for _, pos := range positions {
			s.broadcastBlockState(d, pos, stone)
		}
		s.blockChangesFlushStep()
		if i%32 == 31 {
			b.StopTimer()
			for _, q := range players {
				drainOutboundBench(q)
			}
			b.StartTimer()
		}
	}
}

func BenchmarkLightChangesFlush1000PlayersIdle(b *testing.B) {
	s, _ := flushHotBenchmarkServer(b, 1000, 4, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s.lightChangesFlushStep()
	}
}

func BenchmarkLightChangesFlush1000PlayersSparse(b *testing.B) {
	s, players := flushHotBenchmarkServer(b, 1000, 4, 16)
	d := s.dims[dimOverworld]
	cols := [][2]int{{1, 1}, {10, 10}, {20, 20}, {30, 30}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		d.lightMu.Lock()
		if d.skyDirty == nil {
			d.skyDirty = map[[2]int]map[int]bool{}
		}
		for _, ck := range cols {
			if d.skyDirty[ck] == nil {
				d.skyDirty[ck] = map[int]bool{}
			}
			d.skyDirty[ck][0] = true
		}
		d.lightMu.Unlock()
		s.lightChangesFlushStep()
		if i%32 == 31 {
			b.StopTimer()
			for _, q := range players {
				drainOutboundBench(q)
			}
			b.StartTimer()
		}
	}
}

func BenchmarkMobEffectTick1000PlayersIdle(b *testing.B) {
	s, _ := flushHotBenchmarkServer(b, 1000, 4, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s.clock.count++
		s.mobEffectTickStep()
	}
}

func BenchmarkMobEffectTick1000PlayersSparse(b *testing.B) {
	s, players := flushHotBenchmarkServer(b, 1000, 4, 16)
	for i := range 10 {
		q := players[i*100]
		q.effMu.Lock()
		if q.effects == nil {
			q.effects = map[int32]mobEffectInst{}
		}
		q.effects[effectSpeed] = mobEffectInst{expiry: -1, born: 0, amplifier: 0}
		q.effMu.Unlock()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s.clock.count++
		s.mobEffectTickStep()
	}
}

func BenchmarkEntityTrack1000PlayersIdle(b *testing.B) {
	s, _ := flushHotBenchmarkServer(b, 1000, 4, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s.entityTrackStep()
	}
}

func BenchmarkEntityTrack1000PlayersCrossing(b *testing.B) {
	s, players := flushHotBenchmarkServer(b, 1000, 4, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		delta := float64((i % 2) * 16)
		for k := range 10 {
			q := players[k*100]
			x, y, z, yaw, pitch, ground := q.Pos()
			baseX := float64(((k*100)%32)*16) + 0.5
			q.setPos(baseX+delta, y, z, yaw, pitch, ground)
			_ = x
		}
		s.entityTrackStep()
		if i%32 == 31 {
			b.StopTimer()
			for _, q := range players {
				drainOutboundBench(q)
			}
			b.StartTimer()
		}
	}
}

func BenchmarkVehicleTick1000PlayersIdle(b *testing.B) {
	s, _ := flushHotBenchmarkServer(b, 1000, 4, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s.vehicleTickStep()
	}
}

func BenchmarkChunkTick1000PlayersIdle(b *testing.B) {
	s, _ := flushHotBenchmarkServer(b, 1000, 4, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s.chunkTickStep()
	}
}

func BenchmarkSleepTick1000PlayersIdle(b *testing.B) {
	s, _ := flushHotBenchmarkServer(b, 1000, 4, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s.sleepTickStep()
	}
}
