package server

import (
	"fmt"
	"testing"
)

func TestWaypointRosterChanges(t *testing.T) {
	s, players := motionPlayers(t, 131, true)
	m := s.wpMotion
	check := func(want bool, reason string) {
		t.Helper()
		for _, lanes := range []int{1, 4} {
			s.SimulationWorkers = lanes
			if got := s.wpMotionCurrent(); got != want {
				t.Fatalf("%s with %d lanes: got %v", reason, lanes, got)
			}
			for _, held := range m.checking {
				if held != nil {
					t.Fatal("kept body", reason)
				}
			}
		}
	}
	check(true, "initial")
	for _, i := range []int{0, 64, 65, 130} {
		q := m.peers[i].view.session
		id := q.entityID.Load()
		body, _ := s.entities.GetPtr(id)
		q.active.Store(false)
		check(false, "inactive")
		q.active.Store(true)
		q.state.Store(StateConfiguration)
		check(false, "phase")
		q.state.Store(StatePlay)
		q.setEntityID(0)
		check(false, "unbound")
		q.setEntityID(id)
		old := body.Dim
		body.Dim = "test:away"
		check(false, "dimension")
		body.Dim = old
		body.Passengers = []int32{players[2].entityID.Load()}
		check(false, "passenger")
		body.Passengers = nil
		for _, attr := range []string{"waypoint_transmit_range", "waypoint_receive_range"} {
			body.AttrBase = map[string]float64{attr: 10}
			check(false, attr)
		}
		body.AttrBase = nil
		x, y, z, _, _, _ := q.Pos()
		q.setPos(x+.125, y, z, 0, 0, true)
		check(false, "move within block")
		q.setPos(x, y, z, 0, 0, true)
		q.wpSourceWithdrawn = true
		check(false, "withdrawal")
		q.wpSourceWithdrawn = false
		check(true, "restored")
	}
	s.sessions.Delete(players[4].id)
	check(false, "session removed")
	s.sessions.Store(players[4].id, players[4])
	check(true, "registered again")
	more := s.entities.Spawn(&Entity{Type: EntityTypePlayer, javaPlayer: players[1], Dim: dimOverworld})
	check(false, "extra bound body")
	s.entities.Remove(more.ID)
	pig := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, Living: true})
	check(true, "quiet mob")
	pig.AttrBase = map[string]float64{"waypoint_transmit_range": 1}
	check(false, "additional transmitter")
	s.entities.Remove(pig.ID)
	m.centers++
	check(false, "pending center")
	m.centers--
	check(true, "settled")
	s.waypointTickStep()
	if s.wpMotion != m {
		t.Fatal("lost clean table")
	}
	for _, q := range players {
		if len(q.sendCh) != 0 {
			t.Fatal("replayed marker")
		}
	}
}

// Compare the two sets of inputs to the periodic reuse decision. The
// full capture includes the icon and source tables. No packet output
// or pair matrix is needed for this input-only measurement.
func BenchmarkWaypointRoster(b *testing.B) {
	s := New("unused")
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	const n = 1000
	m := &wpMotionIndex{slot: make(map[*Session]int, n), peers: make([]wpMotionPeer, n)}
	for i := range m.peers {
		q := &Session{id: s.nextID.Add(1), server: s, ver: LatestVersion(), info: clientInfo{ViewDistance: 4}}
		name := fmt.Sprintf("Check%04d", i)
		q.setIdentity(name, offlineUUID(name))
		q.dim.Store(s.dims[dimOverworld])
		q.state.Store(StatePlay)
		q.active.Store(true)
		q.spawned.Store(true)
		q.setPos(float64(16*(i%32))+.5, -60, float64(16*(i/32))+.5, 0, 0, true)
		e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld, UUID: q.getUUID(), javaPlayer: q})
		q.setEntityID(e.ID)
		s.sessions.Store(q.id, q)
		m.slot[q] = i
		m.peers[i] = wpMotionPeer{view: s.wpViewOf(q), source: s.wpSourceOf(e, nil)}
	}
	s.wpMotion = m
	b.Run("capture", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			views := make([]wpView, 0, n)
			s.sessions.Range(func(_, v any) bool {
				views = append(views, s.wpViewOf(v.(*Session)))
				return true
			})
			frame := s.captureWaypointFrame()
			if !s.wpReuseFrame(views, &frame) {
				b.Fatal("unsettled")
			}
		}
	})
	b.Run("check", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !s.wpMotionCurrent() {
				b.Fatal("unsettled")
			}
		}
	})
}
