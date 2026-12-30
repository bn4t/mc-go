package server

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/pprof"
	"sort"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/protocol"
)

// TestCapacityFrames times admitted Java movement, player and world
// simulation, and draining observer packets in one shared flat Overworld.
// Initial chunks are already delivered. This isolates the simulation
// from terrain streaming, skylight, sockets, compression and client cost.
// It cannot establish live server capacity by itself.
func TestCapacityFrames(t *testing.T) {
	wpVerifyTouched = false
	defer func() { wpVerifyTouched = true }()
	if os.Getenv("MCGO_PLAYERS") == "" {
		t.Skip("set MCGO_PLAYERS to run the capacity workload")
	}
	number := func(name string, fallback, lo, hi int) int {
		t.Helper()
		raw := os.Getenv(name)
		if raw == "" {
			return fallback
		}
		v, err := strconv.Atoi(raw)
		if err != nil || v < lo || v > hi {
			t.Fatalf("%s must be in %d..%d", name, lo, hi)
		}
		return v
	}
	n := number("MCGO_PLAYERS", 1000, 4, 4096)
	iters := number("MCGO_FRAMES", 100, 2, 100000)
	gap := number("MCGO_SPACING", 32, 16, 48)
	if gap%16 != 0 {
		t.Fatal("MCGO_SPACING must keep each path inside its starting column (16, 32 or 48)")
	}
	warmup := number("MCGO_WARMUP", 5, 2, 1000)
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	s.MaxPlayers = n
	s.SimulationWorkers = number("MCGO_SIMULATION_WORKERS", 0, 0, 4096)
	if raw := os.Getenv("MCGO_CAPACITY_LOCATOR"); raw != "" {
		if raw != "true" && raw != "false" {
			t.Fatal("MCGO_CAPACITY_LOCATOR must be true or false")
		}
		s.gameRules["minecraft:locator_bar"] = raw
	}
	s.ViewDistance = 4
	s.SimulationDistance = 4
	p := make([]*Session, n)
	width := int(math.Ceil(math.Sqrt(float64(n))))
	home := func(i int) (float64, float64) { return 8.5 + float64(i%width*gap), 8.5 + float64(i/width*gap) }
	seen := make([]int, n)
	observed := make(map[int32]bool, n)
	drain := func() (count, moved, bytes int) {
		for i, q := range p {
			if q.gone() || !q.active.Load() || !q.spawned.Load() {
				t.Fatal(q.id, "disconnected")
			}
			for len(q.sendCh) > 0 {
				pkt := <-q.sendCh
				count++
				if pkt.id == q.ids().PlayEntityTeleportCB || pkt.id == q.ids().PlayMoveEntityPos || pkt.id == q.ids().PlayMoveEntityPosRot {
					id, _, err := protocol.ReadVarIntFromBytes(pkt.data)
					if err != nil || id == q.entityID.Load() {
						t.Fatalf("bad observer movement for %d: id=%d err=%v", i, id, err)
					}
					observed[id] = true
					moved++
					seen[i]++
				}
				bytes += len(pkt.data)
				q.retireOutbound(pkt)
			}
		}
		return
	}
	admitTestCrowd(t, s, p, home)
	defer s.openPacketQueue()()
	samples := make([]float64, 0, iters)
	var init, final runtime.MemStats
	var movement, player, world, draining time.Duration
	var count, moves, bytes int
	if s.OnlineCount() != n {
		t.Fatalf("admitted %d, want %d", s.OnlineCount(), n)
	}
	for step := -warmup; step < iters; step++ {
		if step == 0 {
			clear(seen)
			clear(observed)
			runtime.GC()
			if path := os.Getenv("MCGO_FRAME_CPU"); path != "" {
				// An ordinary -cpuprofile also samples cold admission, the
				// first million pair checks and the initial terrain load.
				f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := pprof.StartCPUProfile(f); err != nil {
					t.Fatal(err)
				}
				defer pprof.StopCPUProfile()
			}
			runtime.ReadMemStats(&init)
		}
		now := time.Now()
		var a, b, c time.Time
		for i, q := range p {
			x, z := home(i)
			phase := float64(step)*0.125 + float64(i)
			x += 1.25 * math.Sin(phase)
			z += 1.25 * math.Cos(phase)
			var packet protocol.Buffer
			packet.Double(x)
			packet.Double(-60)
			packet.Double(z)
			packet.Float(float32(step % 360))
			packet.Float(0)
			packet.Byte(1)
			s.playPacketAction(q, protocol.Packet{ID: q.ids().PlayMovePosRotSB, Data: packet.Bytes()}, (*Server).handleMove)
		}
		s.simulationAction(func() { s.drainPlayPacketsOwned(time.Hour) })
		for i, q := range p {
			x, z := home(i)
			phase := float64(step)*0.125 + float64(i)
			x += 1.25 * math.Sin(phase)
			z += 1.25 * math.Cos(phase)
			xx, _, zz, _, _, _ := q.Pos()
			if xx != x || zz != z {
				t.Fatalf("movement step %d player %d got %g,%g want %g,%g", step, i, xx, zz, x, z)
			}
		}
		a = time.Now()
		s.simulationAction(func() {
			glide := s.playerTickForFrameOwned(1)
			b = time.Now()
			s.gameTickOwned()
			s.finishPlayerGlideFrames(glide)
			c = time.Now()
		})
		cnt, mv, sz := drain()
		d := time.Now()
		if step >= 0 {
			movement += a.Sub(now)
			player += b.Sub(a)
			world += c.Sub(b)
			draining += d.Sub(c)
			count += cnt
			moves += mv
			bytes += sz
			samples = append(samples, d.Sub(now).Seconds()*1e3)
		}
		if step < 0 {
			t.Logf("warm %d %v %v %v %d %d", step, a.Sub(now), b.Sub(a), c.Sub(b), cnt, mv)
		}
	}
	runtime.ReadMemStats(&final)
	sort.Float64s(samples)
	per := func(d time.Duration) float64 { return d.Seconds() * 1e3 / float64(iters) }
	t.Logf("CAP n=%d cores=%d workers=%d spacing=%d locator=%t frames=%d "+
		"move=%.2f player=%.2f world=%.2f drain=%.2f p50=%.2f p95=%.2f p99=%.2f max=%.2f "+
		"allocMB=%.2f heapMB=%.2f packets=%d moves=%d bytes=%d gc=%d",
		n, runtime.GOMAXPROCS(0), s.SimulationWorkers, gap, s.gameRuleBool("minecraft:locator_bar"), iters,
		per(movement), per(player), per(world), per(draining),
		samples[(iters-1)/2], samples[(95*iters+99)/100-1], samples[(99*iters+99)/100-1], samples[iters-1],
		float64(final.TotalAlloc-init.TotalAlloc)/1e6/float64(iters), float64(final.HeapAlloc)/1e6,
		count/iters, moves/iters, bytes/iters, final.NumGC-init.NumGC)
	for i, k := range seen {
		if k == 0 || !observed[p[i].entityID.Load()] {
			t.Fatalf("player %d received %d movements, seen by peers=%t", i, k, observed[p[i].entityID.Load()])
		}
	}
}

// admitTestCrowd puts Java players without sockets into the Overworld. Their
// columns count as delivered and their packets stay in sendCh.
func admitTestCrowd(t *testing.T, s *Server, p []*Session, home func(int) (x, z float64)) {
	t.Helper()
	s.simulationAction(func() {
		for i := range p {
			name := fmt.Sprintf("Cap%05d", i)
			q := &Session{
				id: s.nextID.Add(1), server: s, ver: LatestVersion(), done: make(chan struct{}),
				info: clientInfo{Locale: "en_us", MainHand: 1, ViewDistance: byte(s.ViewDistance)},
			}
			q.java, q.core = q, s
			q.initOutbound()
			q.setIdentity(name, offlineUUID(name))
			q.dim.Store(s.dims[dimOverworld])
			q.initSurvival()
			q.state.Store(StatePlay)
			s.track(q)
			if err := s.reservePlayerOwned(t.Context(), &q.playerRecord); err != nil {
				t.Fatal(name, err)
			}
			x, z := home(i)
			q.setPos(x, -60, z, 0, 0, true)
			q.centerX, q.centerZ = chunkCenterAt(x, z)
			q.centerSet = true
			q.liveTarget = joinPreparationTarget{dimension: q.dimension(), cx: q.centerX, cz: q.centerZ,
				radius: s.ViewDistance, incarnation: q.ID()}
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
			e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, UUID: q.getUUID(), Dim: dimOverworld, X: x, Y: -60, Z: z, javaPlayer: q})
			q.setEntityID(e.ID)
			s.commitPlayerAdmissionOwned(&q.playerRecord)
			q.spawned.Store(true)
			q.loaded.Store(true)
			q.teleportAck.Store(-1)
			p[i] = q
		}
	})
}
