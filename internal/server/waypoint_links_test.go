package server

import (
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"mc-go/internal/protocol"
)

func assertWaypointOutInvariant(t *testing.T, m *wpMotionIndex) {
	t.Helper()
	if m == nil || !m.hasOut {
		return
	}
	n := len(m.peers)
	if len(m.sessions) != n || len(m.pos) != n || len(m.ids) != n {
		t.Fatalf("compact mirrors len mismatch: peers=%d sessions=%d pos=%d ids=%d", n, len(m.sessions), len(m.pos), len(m.ids))
	}
	for i := range m.peers {
		a := &m.peers[i]
		if m.sessions[i] != a.view.session || m.pos[i] != a.source.pos || m.ids[i] != a.source.id {
			t.Fatalf("peer %d compact mirror diverged", i)
		}
		if len(a.out) != n {
			t.Fatalf("peer %d out len=%d want %d", i, len(a.out), n)
		}
		for j := range m.peers {
			if i == j {
				if a.out[j] != nil {
					t.Fatalf("peer %d self link non-nil", i)
				}
				continue
			}
			other := m.peers[j].view.session
			other.wpMu.Lock()
			want := other.wpConns[a.source.id]
			other.wpMu.Unlock()
			if a.out[j] != want {
				t.Fatalf("peer %d->%d out=%p want=%p", i, j, a.out[j], want)
			}
		}
	}
}

func TestWaypointEncodeOpParity(t *testing.T) {
	refEncode := func(op int32, conn *wpConn) []byte {
		b := &protocol.Buffer{}
		b.VarInt(op)
		b.Bool(true)
		b.UUID(conn.uuid)
		if op == 1 {
			b.String("minecraft:default")
			b.Bool(false)
			b.VarInt(wpKindEmpty)
			return b.Bytes()
		}
		b.String(conn.style)
		b.Bool(conn.hasColor)
		if conn.hasColor {
			b.Byte(byte(conn.color >> 16))
			b.Byte(byte(conn.color >> 8))
			b.Byte(byte(conn.color))
		}
		b.VarInt(conn.kind)
		switch conn.kind {
		case wpKindVec3i:
			b.VarInt(conn.lastPos[0])
			b.VarInt(conn.lastPos[1])
			b.VarInt(conn.lastPos[2])
		case wpKindChunk:
			b.VarInt(conn.lastChunk[0])
			b.VarInt(conn.lastChunk[1])
		case wpKindAzimuth:
			b.Float(conn.lastAngle)
		}
		return b.Bytes()
	}

	conns := []*wpConn{
		{kind: wpKindVec3i, uuid: offlineUUID("A"), style: "minecraft:default", lastPos: [3]int32{0, -60, 0}},
		{kind: wpKindVec3i, uuid: offlineUUID("B"), style: "custom:long_waypoint_style_name", hasColor: true, color: 0x123456, lastPos: [3]int32{-29999999, 319, 29999999}},
		{kind: wpKindChunk, uuid: offlineUUID("C"), style: "minecraft:bowtie", hasColor: true, color: 0x303030, lastChunk: [2]int32{-1875000, 1875000}},
		{kind: wpKindAzimuth, uuid: offlineUUID("D"), style: "minecraft:default", lastAngle: -3.1415925},
		{kind: wpKindAzimuth, uuid: offlineUUID("E"), style: "ns:" + strings.Repeat("x", 140), hasColor: true, color: 0xffffff, lastAngle: 0.008726646},
	}
	for _, op := range []int32{0, 1, 2} {
		for _, c := range conns {
			got := wpEncodeOp(op, c)
			want := refEncode(op, c)
			if !bytes.Equal(got, want) {
				t.Fatalf("op=%d kind=%d style=%q got %x want %x", op, c.kind, c.style, got, want)
			}
		}
	}
}

func TestWaypointLinksBudget(t *testing.T) {
	for _, n := range []int{32, 1000, 20000} {
		bytes := int64(8*41) * int64(n) * int64(n)
		if !wpLinksFit(n, bytes) || wpLinksFit(n, bytes-1) {
			t.Fatalf("incorrect link budget for n=%d", n)
		}
	}
	if wpLinksFit(0, math.MaxInt64) || wpLinksFit(31, math.MaxInt64) || wpLinksFit(math.MaxInt, math.MaxInt64) {
		t.Fatal("links admitted outside budget")
	}

	// Lowering Go's memory limit below the link budget (but above the
	// matrix+bits budget) must drop out slices on the next tick while
	// preserving the motion index and producing exact movement packets.
	s, players := motionPlayers(t, 48, true)
	m := s.wpMotion
	if m == nil || !m.hasOut {
		t.Fatal("expected initial direct outgoing links")
	}
	assertWaypointOutInvariant(t, m)

	prev := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(prev)
	n := int64(len(players))
	debug.SetMemoryLimit(8 * 35 * n * n) // fits matrix (32) + bits (33), excludes links (41)
	if s.wpMotionCurrent() {
		t.Fatal("wpMotionCurrent accepted links above lowered memory limit")
	}
	s.simulationAction(s.waypointTickStep)
	if s.wpMotion != m {
		t.Fatal("expected motion index to be reused without links")
	}
	if m.hasOut {
		t.Fatal("expected direct links to be dropped under lower memory limit")
	}
	for i := range m.peers {
		if m.peers[i].out != nil {
			t.Fatalf("peer %d retained out slice after drop", i)
		}
	}
	// Movement must continue working cleanly without direct links.
	q := players[0]
	x, y, z, _, _, _ := q.Pos()
	s.simulationStep(q, func() {
		q.setPos(x+1, y, z, 0, 0, true)
		s.refreshMovementWaypoints(q, true)
	})
	if s.wpMotion != m {
		t.Fatal("movement failed after dropping direct links")
	}
	if len(entityPackets(t, players[1])) == 0 {
		t.Fatal("expected block update after dropping direct links")
	}
}

func TestWaypointLinksEquivalence(t *testing.T) {
	type modeSpec struct {
		name    string
		indexed bool
		workers int
		dropOut bool
	}
	run := func(spec modeSpec) []string {
		const n = 160
		s := simulationTestServer(t)
		s.ViewDistance = 4
		s.SimulationWorkers = spec.workers
		s.simulation.workers.start()
		t.Cleanup(s.simulation.workers.stop)

		players := make([]*Session, n)
		s.simulationAction(func() {
			for i := range players {
				q := entityViewer(t, s, 776, fmt.Sprintf("LinkEq%03d", i))
				q.active.Store(true)
				s.entities.Remove(q.entityID.Load())
				q.info.ViewDistance = 4
				// Pack first 140 players tightly (spacing 4 -> >130 wpOnBlock neighbors to
				// trigger wpVisitBlockParallel), place remaining 20 at chunk/azimuth distances
				// including across the 332-block sphere and X=0 sign cut.
				var x, z float64
				if i < 140 {
					x = float64(i%14)*4 + .5
					z = float64(i/14)*4 + .5
				} else {
					k := i - 140
					switch k % 4 {
					case 0:
						x, z = float64(120+k*16)+.5, .5 // chunk range
					case 1:
						x, z = 331.5+float64(k%5), .5 // straddling 332-block sphere
					case 2:
						x, z = -0.2+float64(k%3)*0.2, 420.5 // X=0 sign cut
					default:
						x, z = -400-float64(k)*17, -360-float64(k)*13
					}
				}
				q.setPos(x, -60, z, 0, 0, true)
				s.sendCenterChunk(q, int(math.Floor(x))>>4, int(math.Floor(z))>>4)
				e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: q.getUUID(), javaPlayer: q, X: x, Y: -60, Z: z})
				q.setEntityID(e.ID)
				players[i] = q
			}
			s.wpDemand = spec.indexed
			s.waypointTickStep()
		})
		if spec.indexed {
			if s.wpMotion == nil || !s.wpMotion.hasOut {
				t.Fatalf("%s: expected indexed motion with direct links", spec.name)
			}
			if spec.dropOut {
				s.wpMotion.dropOut()
			}
			assertWaypointOutInvariant(t, s.wpMotion)
		}
		for _, q := range players {
			entityPackets(t, q)
		}

		var trace []string
		record := func(step int) {
			for i, q := range players {
				if len(q.sendCh) == 0 {
					continue
				}
				var row []string
				for _, p := range entityPackets(t, q) {
					if p.id != q.ids().PlayWaypoint || len(p.data) < 18 {
						continue
					}
					row = append(row, fmt.Sprintf("%x %d %d %x", p.data[2:18], step, i, p.data))
				}
				slices.SortStableFunc(row, func(a, b string) int { return strings.Compare(a[:32], b[:32]) })
				trace = append(trace, row...)
			}
		}

		rng := rand.New(rand.NewPCG(901, 417))
		denseBlockHits := 0
		for step := range 180 {
			switch step {
			case 55:
				// Icon edit + remakeConnections must invalidate and rebuild cleanly.
				target := players[2]
				s.simulationAction(func() {
					target.wpIcon.setStyle("test:custom_pin")
					target.wpIcon.setColor("#33aa77")
					if e, ok := s.entities.GetPtr(target.entityID.Load()); ok {
						s.wpRemakeConnections(e)
					}
				})
				record(step * 4)
				s.simulationAction(func() {
					s.wpDemand = spec.indexed
					s.waypointTickStep()
					if spec.indexed && spec.dropOut && s.wpMotion != nil {
						s.wpMotion.dropOut()
					}
				})
				record(step*4 + 1)
				assertWaypointOutInvariant(t, s.wpMotion)
				continue
			case 110:
				// Simultaneous multi-player center changes settled at the world tick.
				for _, idx := range []int{0, 140, 141} {
					q := players[idx]
					x, y, z, _, _, _ := q.Pos()
					nx, nz := x+32, z+16
					action := func() {
						q.setPos(nx, y, nz, 0, 0, true)
						s.refreshMovementWaypoints(q, true)
						s.sendCenterChunk(q, int(math.Floor(nx))>>4, int(math.Floor(nz))>>4)
					}
					if spec.indexed {
						s.simulationStep(q, action)
					} else {
						s.simulationAction(action)
					}
				}
				record(step * 4)
				s.simulationAction(func() {
					s.wpDemand = spec.indexed
					s.waypointTickStep()
					if spec.indexed && spec.dropOut && s.wpMotion != nil {
						s.wpMotion.dropOut()
					}
				})
				record(step*4 + 1)
				assertWaypointOutInvariant(t, s.wpMotion)
				continue
			case 145:
				// Retire and drop one player's receiver table, then verify recovery.
				victim := players[159]
				s.simulationAction(func() {
					s.wpRetireSource(victim.entityID.Load())
					s.wpDropAll(victim)
				})
				record(step * 4)
				s.simulationAction(func() {
					s.wpDemand = spec.indexed
					s.waypointTickStep()
					if spec.indexed && spec.dropOut && s.wpMotion != nil {
						s.wpMotion.dropOut()
					}
				})
				record(step*4 + 1)
				assertWaypointOutInvariant(t, s.wpMotion)
				continue
			}

			var idx int
			var x, y, z float64
			switch {
			case step%5 == 0:
				// Dense 1-block Manhattan step exercising the direct word.block fast path.
				idx = (step / 5) % 40
				q := players[idx]
				x, y, z, _, _, _ = q.Pos()
				if (step/5)%2 == 0 {
					x += 1
				} else {
					x -= 1
				}
				if spec.indexed && s.wpMotion != nil {
					a := &s.wpMotion.peers[s.wpMotion.slot[q]]
					if a.byMove.block >= 120 {
						denseBlockHits++
					}
				}
			case step%5 == 1:
				// Sub-block step inside anchor disk.
				idx = rng.IntN(n)
				x, y, z, _, _, _ = players[idx].Pos()
				x += 0.12 * (rng.Float64() - 0.5)
				z += 0.12 * (rng.Float64() - 0.5)
			case step%5 == 2:
				// Diagonal step (Manhattan 2 -> share=false -> wpRefreshConn + receiver leg).
				idx = rng.IntN(60)
				x, y, z, _, _, _ = players[idx].Pos()
				x += 1
				z += 1
			case step%5 == 3:
				// Cone/332/sign-cut movement + rebase on distant peers.
				idx = 140 + rng.IntN(n-140)
				x, y, z, _, _, _ = players[idx].Pos()
				x += 3.5 * (rng.Float64() - 0.5)
				z += 3.5 * (rng.Float64() - 0.5)
			default:
				// Chunk crossing with published center update.
				idx = rng.IntN(n)
				x, y, z, _, _, _ = players[idx].Pos()
				x += 16 * (rng.Float64() - 0.5)
				z += 16 * (rng.Float64() - 0.5)
			}
			q := players[idx]
			moveCenter := step%5 == 4
			action := func() {
				px, py, pz, _, _, _ := q.Pos()
				q.setPos(x, y, z, 0, 0, true)
				s.refreshMovementWaypoints(q, x != px || y != py || z != pz)
				if moveCenter {
					s.sendCenterChunk(q, int(math.Floor(x))>>4, int(math.Floor(z))>>4)
				}
			}
			if spec.indexed {
				s.simulationStep(q, action)
			} else {
				s.simulationAction(action)
			}
			record(step * 4)
			if step%12 == 0 {
				s.simulationAction(func() {
					s.wpDemand = spec.indexed
					s.waypointTickStep()
					if spec.indexed && spec.dropOut && s.wpMotion != nil {
						s.wpMotion.dropOut()
					}
				})
				record(step*4 + 1)
			}
			if spec.indexed && step%15 == 0 {
				assertWaypointOutInvariant(t, s.wpMotion)
			}
		}
		assertWaypointOutInvariant(t, s.wpMotion)
		if spec.indexed && denseBlockHits < 10 {
			t.Fatalf("%s: expected >=10 dense block fast-path hits, got %d", spec.name, denseBlockHits)
		}
		if len(trace) < 1000 {
			t.Fatalf("%s: insufficient waypoint trace (%d)", spec.name, len(trace))
		}
		return trace
	}

	want := run(modeSpec{name: "reference", indexed: false, workers: 1})
	for _, spec := range []modeSpec{
		{name: "links_w1", indexed: true, workers: 1},
		{name: "links_w4", indexed: true, workers: 4},
		{name: "noLinks_w4", indexed: true, workers: 4, dropOut: true},
	} {
		got := run(spec)
		if !slices.Equal(got, want) {
			for i := 0; i < min(len(got), len(want)); i++ {
				if got[i] != want[i] {
					t.Fatalf("%s diverged at packet %d:\ngot:  %s\nwant: %s", spec.name, i, got[i], want[i])
				}
			}
			t.Fatalf("%s packet count %d, want %d", spec.name, len(got), len(want))
		}
	}
}

func TestWaypointBlockFastPathMixedIconsAndFallback(t *testing.T) {
	for _, dropOut := range []bool{false, true} {
		t.Run(fmt.Sprintf("dropOut=%v", dropOut), func(t *testing.T) {
			const n = 160
			s := simulationTestServer(t)
			s.ViewDistance = 4
			s.SimulationWorkers = 4
			s.simulation.workers.start()
			t.Cleanup(s.simulation.workers.stop)

			players := make([]*Session, n)
			s.simulationAction(func() {
				for i := range players {
					q := entityViewer(t, s, 776, fmt.Sprintf("ParIcon%03d", i))
					q.active.Store(true)
					s.entities.Remove(q.entityID.Load())
					q.info.ViewDistance = 4
					x := float64(i%16)*2 + .5
					z := float64(i/16)*2 + .5
					q.setPos(x, -60, z, 0, 0, true)
					s.sendCenterChunk(q, int(x)>>4, int(z)>>4)
					e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: q.getUUID(), javaPlayer: q, X: x, Y: -60, Z: z})
					q.setEntityID(e.ID)
					players[i] = q
				}
				s.wpDemand = true
				s.waypointTickStep()
			})
			m := s.wpMotion
			if m == nil || !m.hasOut {
				t.Fatal("expected indexed motion with direct links")
			}
			if dropOut {
				m.dropOut()
			}
			for _, q := range players {
				entityPackets(t, q)
			}

			mover := players[0]
			moverID := mover.entityID.Load()
			// Give several receivers distinct cached icons so the shared
			// wpBlockUpdate cache re-encodes on mismatch and shares on match.
			customIcons := map[int]wpMarker{
				5:   {style: "test:alpha", hasColor: true, color: 0x112233},
				42:  {style: "test:beta", hasColor: false},
				99:  {style: "test:alpha", hasColor: true, color: 0x112233},
				140: {style: "minecraft:default", hasColor: true, color: 0xabcdef},
			}
			for idx, icon := range customIcons {
				c := players[idx].wpConns[moverID]
				c.style, c.hasColor, c.color = icon.style, icon.hasColor, icon.color
			}
			// Corrupt one receiver's lastPos so update.send returns false and
			// exercises the wpRefreshConn fallback path inside the block fast path.
			const missIdx = 73
			players[missIdx].wpConns[moverID].lastPos = [3]int32{999, -60, 999}

			x, y, z, _, _, _ := mover.Pos()
			s.simulationStep(mover, func() {
				mover.setPos(x+1, y, z, 0, 0, true)
				s.refreshMovementWaypoints(mover, true)
			})
			if s.wpMotion == nil {
				t.Fatal("expected motion index to survive single-receiver fallback")
			}
			assertWaypointOutInvariant(t, s.wpMotion)

			wantBlock := [3]int32{int32(math.Floor(x + 1)), int32(math.Floor(y)), int32(math.Floor(z))}
			for idx := 1; idx < n; idx++ {
				q := players[idx]
				pkts := entityPackets(t, q)
				if len(pkts) != 1 || pkts[0].id != q.ids().PlayWaypoint {
					t.Fatalf("receiver %d got %d packets, want 1", idx, len(pkts))
				}
				c := q.wpConns[moverID]
				if c == nil || c.kind != wpKindVec3i || c.lastPos != wantBlock {
					t.Fatalf("receiver %d conn mismatch: %+v", idx, c)
				}
				if idx == missIdx {
					// Fallback remade the broken connection -> TRACK (op 0).
					if !bytes.Equal(pkts[0].data, wpEncodeOp(0, c)) {
						t.Fatalf("fallback receiver %d got %x want TRACK %x", idx, pkts[0].data, wpEncodeOp(0, c))
					}
					continue
				}
				if icon, ok := customIcons[idx]; ok {
					if c.style != icon.style || c.hasColor != icon.hasColor || c.color != icon.color {
						t.Fatalf("receiver %d lost custom icon", idx)
					}
				}
				if !bytes.Equal(pkts[0].data, wpEncodeOp(2, c)) {
					t.Fatalf("receiver %d got %x want UPDATE %x", idx, pkts[0].data, wpEncodeOp(2, c))
				}
			}
		})
	}
}

func TestWaypointMoverSnapshotAndViewMatchesRegular(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 4
	q := entityViewer(t, s, 776, "SnapCheck")
	q.active.Store(true)
	q.info.ViewDistance = 3
	q.setPos(17.25, -60, -9.75, 0, 0, true)
	body, ok := s.entities.GetPtr(q.entityID.Load())
	if !ok {
		t.Fatal("missing player body")
	}

	assertEqual := func(label string) {
		t.Helper()
		gotV, gotS := s.wpMoverSnapshot(q, body)
		wantV, wantS := s.wpViewOf(q), s.wpSourceOf(body, nil)
		if gotV != wantV || gotS != wantS {
			t.Fatalf("%s snapshot mismatch:\ngot:  %+v %+v\nwant: %+v %+v", label, gotV, gotS, wantV, wantS)
		}
		serverVD := s.currentViewDistance()
		if got := s.wpViewMatchesRegular(q, &wantV, serverVD); got != (wantV.receive == 6e7) {
			t.Fatalf("%s wpViewMatchesRegular(same) = %v, want %v", label, got, wantV.receive == 6e7)
		}
		altered := wantV
		altered.x += 0.5
		if s.wpViewMatchesRegular(q, &altered, serverVD) {
			t.Fatalf("%s accepted altered x", label)
		}
		altered = wantV
		altered.radius++
		if s.wpViewMatchesRegular(q, &altered, serverVD) {
			t.Fatalf("%s accepted altered radius", label)
		}
	}

	assertEqual("uncentered")
	s.sendCenterChunk(q, 1, -1)
	assertEqual("centered")
	q.setMode(GameModeSpectator)
	assertEqual("spectator")
	q.setMode(GameModeSurvival)
	q.sentMu.Lock()
	q.centerSet = false
	q.changingDimension = true
	q.sentMu.Unlock()
	assertEqual("changingDimension")
	q.changingDimension = false
	s.sendCenterChunk(q, 1, -1)
	body.AttrBase = map[string]float64{"waypoint_receive_range": 100, "waypoint_transmit_range": 200}
	assertEqual("customAttr")
	body.AttrBase = nil
	q.wpSourceWithdrawn = true
	assertEqual("withdrawn")
	q.wpSourceWithdrawn = false
	q.active.Store(false)
	assertEqual("inactive")
	q.active.Store(true)
	assertEqual("restored")
}

func benchmarkWaypointGrid(b *testing.B, n, spacing, viewDist int, workers int) (*Server, []*Session, []*Entity) {
	b.Helper()
	s := New("unused")
	s.ViewDistance = viewDist
	s.SimulationWorkers = workers
	s.simulation.workers.start()
	b.Cleanup(s.Stop)

	players := make([]*Session, n)
	bodies := make([]*Entity, n)
	width := int(math.Ceil(math.Sqrt(float64(n))))
	for i := range players {
		q := &Session{
			id: s.nextID.Add(1), server: s, ver: LatestVersion(), done: make(chan struct{}),
			sendCh: make(chan sendPkt, 4096), info: clientInfo{ViewDistance: byte(viewDist)},
			outPacketLimit: 4096, outByteLimit: 16 << 20,
		}
		name := fmt.Sprintf("WpBench%04d", i)
		q.java = q
		q.setIdentity(name, offlineUUID(name))
		q.dim.Store(s.dims[dimOverworld])
		q.state.Store(StatePlay)
		q.active.Store(true)
		q.spawned.Store(true)
		x := float64(i%width*spacing) + 4.5
		z := float64(i/width*spacing) + 4.5
		q.setPos(x, -60, z, 0, 0, true)
		s.sendCenterChunk(q, int(x)>>4, int(z)>>4)
		s.track(q)
		e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: q.getUUID(), javaPlayer: q, X: x, Y: -60, Z: z})
		q.setEntityID(e.ID)
		players[i] = q
		bodies[i] = e
	}
	s.wpDemand = true
	s.waypointTickStep()
	if s.wpMotion == nil {
		b.Fatal("expected wpMotion index")
	}
	for _, q := range players {
		if q.gone() {
			b.Fatalf("session %s closed during benchmark", q.getName())
		}
		for len(q.sendCh) > 0 {
			q.retireOutbound(<-q.sendCh)
		}
	}
	return s, players, bodies
}

func BenchmarkWaypointVisitMovement(b *testing.B) {
	drain := func(b *testing.B, players []*Session) {
		b.Helper()
		for _, q := range players {
			if q.gone() {
				b.Fatalf("session %s closed", q.getName())
			}
			for len(q.sendCh) > 0 {
				q.retireOutbound(<-q.sendCh)
			}
		}
	}

	for _, tc := range []struct {
		name    string
		n       int
		spacing int
		view    int
		workers int
		mode    string
		dropOut bool
	}{
		{name: "1000_blockStep_links_w1", n: 1000, spacing: 16, view: 4, workers: 1, mode: "blockStep"},
		{name: "1000_blockStep_noLinks_w1", n: 1000, spacing: 16, view: 4, workers: 1, mode: "blockStep", dropOut: true},
		{name: "1000_subBlock_links_w1", n: 1000, spacing: 16, view: 4, workers: 1, mode: "subBlock"},
		{name: "1000_diagStep_links_w1", n: 1000, spacing: 16, view: 4, workers: 1, mode: "diagStep"},
		{name: "1000_diagStep_noLinks_w1", n: 1000, spacing: 16, view: 4, workers: 1, mode: "diagStep", dropOut: true},
		{name: "512_denseBlockStep_links_w1", n: 512, spacing: 4, view: 4, workers: 1, mode: "blockStep"},
		{name: "512_denseBlockStep_noLinks_w1", n: 512, spacing: 4, view: 4, workers: 1, mode: "blockStep", dropOut: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s, players, bodies := benchmarkWaypointGrid(b, tc.n, tc.spacing, tc.view, tc.workers)
			if tc.dropOut {
				s.wpMotion.dropOut()
			}
			width := int(math.Ceil(math.Sqrt(float64(tc.n))))
			b.Cleanup(func() { s.wpMover = nil })
			b.ReportAllocs()
			b.ResetTimer()
			var packets int64
			for iter := 0; iter < b.N; iter++ {
				idx := iter % tc.n
				q := players[idx]
				e := bodies[idx]
				baseX := float64(idx%width*tc.spacing) + 4.5
				baseZ := float64(idx/width*tc.spacing) + 4.5
				round := iter / tc.n
				var x, z float64
				switch tc.mode {
				case "blockStep":
					if round%2 == 0 {
						x, z = baseX+1.0, baseZ
					} else {
						x, z = baseX, baseZ
					}
				case "subBlock":
					if round%2 == 0 {
						x, z = baseX+0.25, baseZ+0.15
					} else {
						x, z = baseX-0.25, baseZ-0.15
					}
				case "diagStep":
					if round%2 == 0 {
						x, z = baseX+1.0, baseZ+1.0
					} else {
						x, z = baseX, baseZ
					}
				}
				q.setPos(x, -60, z, 0, 0, true)
				s.wpMover = q
				if !s.wpVisitMovement(q, e, true) {
					b.Fatal("wpVisitMovement fell back")
				}
				if (iter+1)%512 == 0 {
					b.StopTimer()
					for _, p := range players {
						packets += int64(len(p.sendCh))
					}
					drain(b, players)
					b.StartTimer()
				}
			}
			b.StopTimer()
			for _, p := range players {
				packets += int64(len(p.sendCh))
			}
			drain(b, players)
			b.ReportMetric(float64(packets)/float64(b.N), "packets/op")
		})
	}
}

func BenchmarkWaypointValidateMotion(b *testing.B) {
	for _, workers := range []int{1, 4} {
		b.Run(fmt.Sprintf("1000_w%d", workers), func(b *testing.B) {
			s, _, _ := benchmarkWaypointGrid(b, 1000, 16, 4, workers)
			b.ReportAllocs()
			for b.Loop() {
				s.wpMotion.recheck = true
				s.wpValidateMotion()
				if s.wpMotion == nil {
					b.Fatal("index invalidated")
				}
			}
		})
	}
}
