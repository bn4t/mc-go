package server

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func TestWaypointAngleBound(t *testing.T) {
	// For normal gameplay distances the estimate's exponent shifts by
	// minus one for every factor of four in squared distance. Within
	// each subinterval the seed estimate decreases and sqrt increases.
	// Cross the endpoints to bound every input, not just the samples.
	estimate := func(x float64) float64 { return math.Float64frombits(6910469410427058090 - (math.Float64bits(x) >> 1)) }
	for i := 0; i < 3*1024; i++ {
		x := 1 + float64(i)/1024
		y := x + 1.0/1024
		a, b := math.Sqrt(x)*estimate(y), math.Sqrt(y)*estimate(x)
		refine := func(z float64) float64 { return z * (1.5 - .5*z*z) }
		if a < .95 || b > 1.05 || min(refine(a), refine(b)) < .9971 {
			t.Fatalf("[%g,%g] refinement bounds %g %g", x, y, a, b)
		}
	}
	rng := rand.New(rand.NewPCG(928, 273))
	const samples = 50000
	accepted := 0
	for k := 0; k < samples; k++ {
		r := math.Exp(rng.Float64() * math.Log(3e7))
		angle := (rng.Float64()*2 - 1) * math.Pi
		x, z := r*math.Sin(angle), -r*math.Cos(angle)
		y := rng.Float64() * 1000
		if k%11 == 0 {
			x = 1e-10
		}
		if k%13 == 0 {
			z = 1e-9
		}
		want := math.Atan2(x, -z)
		got := float32(mthAtan2(x, -z))
		if math.Abs(float64(got)-want) > wpAngleReserve {
			t.Fatal("angle", x, z, got, want)
		}
		last := got + float32((rng.Float64()*2-1)*wpAzimuthEpsilon)
		reverse := float32(mthAtan2(-x, z)) + float32((rng.Float64()*2-1)*wpAzimuthEpsilon)
		a := wpMotionPeer{limits: make([]wpLimit, 2)}
		b := wpMotionPeer{limits: make([]wpLimit, 2)}
		ab := wpAngleLimit(x, y, z, last)
		ba := wpAngleLimit(-x, -y, -z, reverse)
		if !wpLinkLimits(&a, &b, 0, 1, ab, ba) || a.limits[1].kind != wpInCone {
			continue
		}
		safe := func(nx, ny, nz float64) bool {
			stable := a.limits[1].contains(nx, ny, nz)
			if stable != b.limits[0].contains(-nx, -ny, -nz) {
				t.Fatalf("asymmetric check for %v,%v,%v", nx, ny, nz)
			}
			if !stable {
				return false
			}
			angle := float32(mthAtan2(nx, -nz))
			back := float32(mthAtan2(-nx, nz))
			if math.Sqrt(float64(nx*nx)+float64(ny*ny)+float64(nz*nz)) <= wpAzimuthDist || math.Abs(float64(angle-last)) > wpAzimuthEpsilon || math.Abs(float64(back-reverse)) > wpAzimuthEpsilon {
				t.Fatalf("unsafe turn %v,%v,%v to %v,%v,%v, angle %g to %g, reverse %g to %g", x, y, z, nx, ny, nz, last, angle, reverse, back)
			}
			return true
		}
		if safe(x, y, z) {
			accepted++
		}
		// Exercise both boundaries including the tangent rounding gap,
		// signed cut, changing height and the exact distance threshold.
		l := a.limits[1]
		for _, d := range []float64{float64(l.lower), float64(l.upper), (rng.Float64()*2 - 1) * wpAzimuthEpsilon * 2} {
			for _, factor := range []float64{.99999, 1.00001} {
				sin, cos := math.Sincos(d * factor)
				safe(x*cos-z*sin, y, z*cos+x*sin)
			}
		}
		safe(-x, y, z)
		safe(x*3, -y, z*3)
		safe(0, y, z)
		h := math.Hypot(x, z)
		for _, dist := range []float64{wpAzimuthDist - 1e-7, wpAzimuthDist, wpAzimuthDist + 1e-7} {
			safe(x/h*dist, 0, z/h*dist)
		}
	}
	if accepted < samples/2 {
		t.Fatalf("only %d useful bounds", accepted)
	}
}

func TestWaypointTurnWithoutPacket(t *testing.T) {
	// Radial movement and equal translations can be arbitrarily long
	// without affecting the bearing. Each active direction still gets
	// its own exact range, sign and send threshold.
	l := wpAngleLimit(400, 0, 0, float32(math.Pi/2))
	if l.kind != wpInCone || !l.contains(50000, 0, 0) || !l.contains(400, 1000, 3) {
		t.Fatal("stable bearing")
	}
	for _, v := range [][3]float64{{332, 0, 0}, {1, 0, 1}, {0, 2000, 0}, {-400, 0, 0}, {400, 0, 4}, {400, 0, -4}} {
		if l.contains(v[0], v[1], v[2]) {
			t.Fatal("should visit", v)
		}
	}
}

func motionPlayers(t *testing.T, n int, fast bool) (*Server, []*Session) {
	t.Helper()
	s := simulationTestServer(t)
	s.ViewDistance = 4
	players := make([]*Session, n)
	s.simulationAction(func() {
		for i := range players {
			q := entityViewer(t, s, 776, fmt.Sprintf("Marker%d", i))
			q.active.Store(true)
			s.entities.Remove(q.entityID.Load())
			q.info.ViewDistance = byte(2 + i%3)
			x, z := float64(i%8)*64+.5, float64(i/8)*173+.5
			if i == 1 {
				x = 32.5
			}
			if i == 2 {
				x = 332.5
			}
			q.setPos(x, -60, z, 0, 0, true)
			e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: q.getUUID(), javaPlayer: q, X: x, Y: -60, Z: z})
			q.setEntityID(e.ID)
			players[i] = q
		}
		s.wpDemand = fast
		s.waypointTickStep()
	})
	if (s.wpMotion != nil) != fast {
		t.Fatal("unexpected opening index", fast)
	}
	for _, q := range players {
		if got := len(entityPackets(t, q)); got != n-1 {
			t.Fatalf("opening %d, want %d", got, n-1)
		}
	}
	return s, players
}

func TestWaypointMotionEquivalence(t *testing.T) {
	run := func(fast bool) []string {
		s, players := motionPlayers(t, 40, fast)
		var trace []string
		record := func(step int) {
			for i, q := range players {
				if len(q.sendCh) == 0 {
					continue
				}
				var row []string
				for _, p := range entityPackets(t, q) {
					if p.id != q.ids().PlayWaypoint || len(p.data) < 18 {
						t.Fatal("unexpected packet", p.id)
					}
					row = append(row, fmt.Sprintf("%x %d %d %x", p.data[2:18], step, i, p.data))
				}
				slices.SortStableFunc(row, func(a, b string) int { return strings.Compare(a[:32], b[:32]) })
				trace = append(trace, row...)
			}
		}
		rng := rand.New(rand.NewPCG(44, 62))
		indexed := 0
		for step := range 1450 {
			q := players[rng.IntN(len(players))]
			x, y, z, _, _, _ := q.Pos()
			switch {
			case step < 400:
				// Repeated sub-block changes through the ±pi cut and 332 boundary.
				q = players[0]
				x, y, z = .5+3*math.Sin(float64(step)*.055), -60, .5
			case step%113 == 0:
				x, z = 1700*(rng.Float64()-.5), 1500*(rng.Float64()-.5)
			case step%17 == 0:
				x, y, z = math.Floor(x), math.Floor(y), math.Floor(z)
			default:
				x += .4 * (rng.Float64() - .5)
				y += .1 * (rng.Float64() - .5)
				z += .6 * (rng.Float64() - .5)
			}
			action := func() {
				px, py, pz, _, _, _ := q.Pos()
				q.setPos(x, y, z, 0, 0, true)
				s.refreshMovementWaypoints(q, x != px || y != py || z != pz)
			}
			if fast {
				s.simulationStep(q, action)
			} else {
				s.simulationAction(action)
			}
			if s.wpMotion != nil {
				indexed++
			}
			record(2 * step)
			if step%19 == 0 {
				s.simulationAction(s.waypointTickStep)
				record(2*step + 1)
			}
		}
		if fast && indexed < 1200 {
			t.Fatalf("only %d indexed moves", indexed)
		}
		if len(trace) < 800 {
			t.Fatal("insufficient motion", len(trace))
		}
		return trace
	}
	want, got := run(false), run(true)
	if !slices.Equal(got, want) {
		for i := 0; i < min(len(got), len(want)); i++ {
			if got[i] != want[i] {
				t.Fatalf("packet %d got %s want %s", i, got[i], want[i])
			}
		}
		t.Fatalf("%d packets, want %d", len(got), len(want))
	}
}

func TestWaypointMotionInvalidation(t *testing.T) {
	s, players := motionPlayers(t, 32, true)
	a, b := players[0], players[1]
	body, _ := s.entities.GetPtr(b.entityID.Load())
	move := func() { s.simulationStep(a, func() { s.refreshMovementWaypoints(a, false) }) }
	move()
	if s.wpMotion == nil {
		t.Fatal("clean snapshot rejected")
	}
	s.simulationAction(func() { body.AttrBase = map[string]float64{"waypoint_transmit_range": 1} })
	move()
	if s.wpMotion != nil || a.wpConns[body.ID] != nil {
		t.Fatal("range change ignored")
	}
	s.simulationAction(func() { body.AttrBase = nil; s.waypointTickStep() })
	if s.wpMotion == nil {
		t.Fatal("no rebuild after range reset")
	}
	s.simulationAction(func() { body.Passengers = []int32{a.entityID.Load()} })
	move()
	if s.wpMotion != nil || a.wpConns[body.ID] != nil {
		t.Fatal("passenger change ignored")
	}
	s.simulationAction(func() { body.Passengers = nil; s.waypointTickStep() })
	if s.wpMotion == nil {
		t.Fatal("no rebuild after dismount")
	}
	s.simulationAction(func() { b.setPos(900, 64, 90, 0, 0, true) })
	move()
	if s.wpMotion != nil || a.wpConns[body.ID].kind != wpKindAzimuth {
		t.Fatal("other player's direct move missed")
	}
	s.simulationAction(s.waypointTickStep)
	if s.wpMotion == nil {
		t.Fatal("expected stable frame")
	}
	if !s.queueSimulationAction(func() { b.setMode(GameModeSpectator) }) {
		t.Fatal("queue")
	}
	move()
	move()
	if s.wpMotion != nil || a.wpConns[body.ID] != nil {
		t.Fatal("queued action missed")
	}
	s.simulationAction(func() { b.setMode(GameModeSurvival); s.waypointTickStep() })
	if s.wpMotion == nil {
		t.Fatal("no rebuild after spectator return")
	}
	s.simulationAction(func() { s.wpClearReceiver(a) })
	if s.wpMotion != nil {
		t.Fatal("kept detached connections")
	}
	move()
	if len(a.wpConns) != 31 {
		t.Fatal("did not restore row")
	}
	s.simulationAction(s.waypointTickStep)
	if s.wpMotion == nil {
		t.Fatal("no rebuilt row")
	}
	s.simulationAction(func() {
		s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, Living: true, AttrBase: map[string]float64{"waypoint_transmit_range": 400}})
	})
	move()
	if s.wpMotion != nil {
		t.Fatal("custom transmitter missed")
	}
}

func TestWaypointMotionBackpressure(t *testing.T) {
	s, players := motionPlayers(t, 32, true)
	slow, b := players[0], players[1]
	slow.outPacketLimit = 1
	for step := 1; step <= 2; step++ {
		s.simulationStep(b, func() {
			b.setPos(32.5+float64(step), -60, .5, 0, 0, true)
			s.refreshMovementWaypoints(b, true)
		})
	}
	if !slow.gone() || len(slow.sendCh) != 1 || s.wpMotion == nil {
		t.Fatal("missing bounded disconnect", slow.gone(), len(slow.sendCh), s.wpMotion != nil)
	}
	for _, p := range players[1:] {
		if p.gone() {
			t.Fatal("other receiver closed", p.id)
		}
	}
}

func TestWaypointMotionPublishedCenter(t *testing.T) {
	for _, worldFirst := range []bool{false, true} {
		s, p := motionPlayers(t, 32, true)
		viewer, source := p[0], p[3]
		body := source.entityID.Load()
		if viewer.wpConns[body].kind != wpKindChunk {
			t.Fatal("expected a remote marker")
		}
		// Keep the old center for the viewer movement leg. The marker
		// remains remote until a source action or receiver visit.
		s.simulationStep(viewer, func() {
			s.sendCenterChunk(viewer, 0, 0)
			viewer.setPos(177, -60, .5, 0, 0, true)
			s.refreshMovementWaypoints(viewer, true)
			s.sendCenterChunk(viewer, 11, 0)
		})
		if s.wpMotion == nil || s.wpMotion.centers != 1 || viewer.wpConns[body].kind != wpKindChunk {
			t.Fatal("premature marker or missing pending row")
		}
		entityPackets(t, viewer)
		if !worldFirst {
			s.simulationStep(source, func() {
				source.setPos(192.51, -60, .5, 0, 0, true)
				s.refreshMovementWaypoints(source, true)
			})
			if viewer.wpConns[body].kind != wpKindVec3i {
				t.Fatal("a new source action missed the center change")
			}
		}
		s.simulationAction(s.waypointTickStep)
		if viewer.wpConns[body].kind != wpKindVec3i || s.wpMotion == nil || s.wpMotion.centers != 0 {
			t.Fatal("pending center not settled")
		}
		got := 0
		for _, p := range entityPackets(t, viewer) {
			if len(p.data) >= 18 && [16]byte(p.data[2:18]) == source.getUUID() {
				if p.data[0] != 0 {
					t.Fatal("expected TRACK")
				}
				got++
			}
		}
		if got != 1 {
			t.Fatalf("expected a single replacement, got %d", got)
		}
	}
}

func TestWaypointMotionBudget(t *testing.T) {
	for _, n := range []int{32, 1000, 20000} {
		bytes := int64(8*32) * int64(n) * int64(n)
		if !wpMotionFits(n, bytes) || wpMotionFits(n, bytes-1) {
			t.Fatal("incorrect matrix limit", n)
		}
	}
	if wpMotionFits(0, math.MaxInt64) || wpMotionFits(31, math.MaxInt64) || wpMotionFits(math.MaxInt, math.MaxInt64) {
		t.Fatal("unexpected matrix size")
	}
}

func TestWaypointUnstableRemakes(t *testing.T) {
	s, p := motionPlayers(t, 32, true)
	viewer, source := p[0], p[1]
	s.simulationAction(func() {
		source.setPos(.5, 350, .5, 0, 0, true)
		s.wpDemand = true
		s.waypointTickStep()
	})
	// The sender is over 332 blocks from the receiver but still in a
	// visible column. Every receiver visit must remake the azimuth.
	if s.wpMotion != nil {
		t.Fatal("accepted a permanently broken azimuth")
	}
	for step := 0; step < 3; step++ {
		entityPackets(t, viewer)
		s.simulationAction(s.waypointTickStep)
		var found int
		for _, packet := range entityPackets(t, viewer) {
			if len(packet.data) >= 18 && [16]byte(packet.data[2:18]) == source.getUUID() && packet.data[0] == 0 {
				found++
			}
		}
		if found != 1 {
			t.Fatalf("step %d, got %d replacements", step, found)
		}
	}
}
