package server

import (
	"fmt"
	"math"
	"sync"
	"testing"

	"mc-go/internal/protocol"
)

func newMovementBenchSetup(b *testing.B, n, spacing int, mode byte) (*Server, []*Session, [][2]float64) {
	b.Helper()
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	s.gameRules["minecraft:locator_bar"] = "false"
	s.MaxPlayers = n
	s.ViewDistance = 2
	s.SimulationDistance = 2
	s.GameMode = mode
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})

	players := make([]*Session, n)
	homes := make([][2]float64, n)
	width := int(math.Ceil(math.Sqrt(float64(n))))
	s.simulationAction(func() {
		for i := range n {
			name := fmt.Sprintf("Mov%05d", i)
			q := &Session{
				id:     s.nextID.Add(1),
				server: s,
				ver:    LatestVersion(),
				done:   make(chan struct{}),
				info:   clientInfo{Locale: "en_us", MainHand: 1, ViewDistance: byte(s.ViewDistance)},
			}
			q.java, q.core = q, s
			q.profile, _ = s.javaProfileFor(ProtocolVersion)
			q.initOutbound()
			q.setIdentity(name, offlineUUID(name))
			q.dim.Store(s.dims[dimOverworld])
			q.initSurvival()
			q.modeMu.Lock()
			q.gameMode = mode
			q.modeMu.Unlock()
			q.state.Store(StatePlay)
			s.track(q)
			if err := s.reservePlayerOwned(b.Context(), &q.playerRecord); err != nil {
				b.Fatal(name, err)
			}
			x := 8.5 + float64((i%width)*spacing)
			z := 8.5 + float64((i/width)*spacing)
			homes[i] = [2]float64{x, z}
			q.setPos(x, -60, z, 0, 0, true)
			q.centerX, q.centerZ = chunkCenterAt(x, z)
			q.centerSet = true
			q.liveTarget = joinPreparationTarget{
				dimension:   q.dimension(),
				cx:          q.centerX,
				cz:          q.centerZ,
				radius:      s.ViewDistance,
				incarnation: q.ID(),
			}
			q.liveTargetSet = true
			q.queued = make(map[[2]int]bool)
			q.sent = make(map[[2]int]bool)
			edge := s.ViewDistance + 1
			for dx := -edge; dx <= edge; dx++ {
				for dz := -edge; dz <= edge; dz++ {
					if chunkInWindow(s.ViewDistance, dx, dz) {
						k := [2]int{q.centerX + dx, q.centerZ + dz}
						q.sent[k] = true
						q.queued[k] = true
					}
				}
			}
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
		s.preparePlayerTerrain(players)
	})
	return s, players, homes
}

func makeMovePosRotPacket(x, y, z float64, yaw, pitch float32, flags byte) protocol.Packet {
	var buf protocol.Buffer
	buf.Double(x)
	buf.Double(y)
	buf.Double(z)
	buf.Float(yaw)
	buf.Float(pitch)
	buf.Byte(flags)
	return protocol.Packet{ID: IDPlayMovePosRotSB, Data: buf.Bytes()}
}

func BenchmarkHandleMoveSingle(b *testing.B) {
	s, players, homes := newMovementBenchSetup(b, 64, 48, GameModeSurvival)
	q := players[0]
	hx, hz := homes[0][0], homes[0][1]
	pkts := [2]protocol.Packet{
		makeMovePosRotPacket(hx+0.25, -60, hz+0.125, 45, 0, 1),
		makeMovePosRotPacket(hx-0.25, -60, hz-0.125, 90, 0, 1),
	}
	// Warm up one move so tracking baseline is established.
	s.simulationAction(func() {
		s.handleMove(q, pkts[0])
	})
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		pkt := pkts[i&1]
		i++
		s.simulationStep(q, func() {
			s.handleMove(q, pkt)
		})
	}
}

func BenchmarkMovement1000SerialSteady(b *testing.B) {
	const n = 1000
	s, players, homes := newMovementBenchSetup(b, n, 48, GameModeSurvival)
	pkts := make([][2]protocol.Packet, n)
	for i := range n {
		hx, hz := homes[i][0], homes[i][1]
		pkts[i][0] = makeMovePosRotPacket(hx+0.25, -60, hz+0.125, 45, 0, 1)
		pkts[i][1] = makeMovePosRotPacket(hx-0.25, -60, hz-0.125, 90, 0, 1)
	}
	// Warm up
	for i, q := range players {
		s.playPacketAction(q, pkts[i][0], (*Server).handleMove)
	}
	b.ReportAllocs()
	b.ResetTimer()
	step := 1
	for b.Loop() {
		slot := step & 1
		step++
		for i, q := range players {
			s.playPacketAction(q, pkts[i][slot], (*Server).handleMove)
		}
	}
}

func BenchmarkMovement1000BatchSteady(b *testing.B) {
	const n = 1000
	const batchWorkers = 64
	s, players, homes := newMovementBenchSetup(b, n, 48, GameModeSurvival)
	pkts := make([][2]protocol.Packet, n)
	for i := range n {
		hx, hz := homes[i][0], homes[i][1]
		pkts[i][0] = makeMovePosRotPacket(hx+0.25, -60, hz+0.125, 45, 0, 1)
		pkts[i][1] = makeMovePosRotPacket(hx-0.25, -60, hz-0.125, 90, 0, 1)
	}
	for i, q := range players {
		s.playPacketAction(q, pkts[i][0], (*Server).handleMove)
	}
	b.ReportAllocs()
	b.ResetTimer()
	step := 1
	for b.Loop() {
		slot := step & 1
		step++
		var wg sync.WaitGroup
		wg.Add(batchWorkers)
		for w := range batchWorkers {
			go func(w int) {
				defer wg.Done()
				for i := w; i < n; i += batchWorkers {
					s.playPacketAction(players[i], pkts[i][slot], (*Server).handleMove)
				}
			}(w)
		}
		wg.Wait()
	}
}

func BenchmarkMovement1000BatchUnprepared(b *testing.B) {
	const n = 1000
	const batchWorkers = 64
	s, players, homes := newMovementBenchSetup(b, n, 48, GameModeSurvival)
	pkts := make([][2]protocol.Packet, n)
	for i := range n {
		hx, hz := homes[i][0], homes[i][1]
		pkts[i][0] = makeMovePosRotPacket(hx+0.25, -60, hz+0.125, 45, 0, 1)
		pkts[i][1] = makeMovePosRotPacket(hx-0.25, -60, hz-0.125, 90, 0, 1)
	}
	for i, q := range players {
		s.playPacketAction(q, pkts[i][0], (*Server).handleMove)
	}
	b.ReportAllocs()
	b.ResetTimer()
	step := 1
	for b.Loop() {
		b.StopTimer()
		for _, q := range players {
			q.terrain = playerTerrain{}
		}
		slot := step & 1
		step++
		b.StartTimer()
		var wg sync.WaitGroup
		wg.Add(batchWorkers)
		for w := range batchWorkers {
			go func(w int) {
				defer wg.Done()
				for i := w; i < n; i += batchWorkers {
					s.playPacketAction(players[i], pkts[i][slot], (*Server).handleMove)
				}
			}(w)
		}
		wg.Wait()
	}
}
