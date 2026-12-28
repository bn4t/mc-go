package server

import "testing"

func TestWaypointMemberGeneration(t *testing.T) {
	s, players := motionPlayers(t, 73, true)
	m := s.wpMotion
	q := players[8]
	check := func(same, cached bool, reason string) {
		t.Helper()
		for range 2 {
			got := s.wpSameInputs(m)
			fast := m.members != nil && m.members == s.sessions.snapshot()
			if got != same || fast != cached {
				t.Fatalf("%s got same=%v cached=%v", reason, got, fast)
			}
			for _, held := range m.checking {
				if held != nil {
					t.Fatal("retained body", reason)
				}
			}
		}
	}
	check(true, true, "first")
	replacement := &Session{id: q.id, ver: LatestVersion()}
	replacement.state.Store(StatePlay)
	replacement.active.Store(true)
	replacement.setEntityID(q.entityID.Load())
	s.sessions.Store(q.id, replacement)
	check(false, false, "same ID new session")
	s.sessions.Store(q.id, q)
	check(true, true, "restored")
	other := &Session{id: s.nextID.Add(1), ver: LatestVersion()}
	other.state.Store(StateConfiguration)
	other.setEntityID(5790)
	s.sessions.Store(other.id, other)
	check(true, false, "connection outside Play")
	other.state.Store(StatePlay)
	check(false, false, "new participant without registration")
	other.setEntityID(0)
	check(true, false, "temporarily unbound")
	other.setEntityID(5790)
	check(false, false, "new body without registration")
	s.sessions.Delete(other.id)
	check(true, true, "departed")
	id := q.entityID.Load()
	q.setEntityID(players[9].entityID.Load())
	check(false, true, "changed entity ID")
	q.setEntityID(id)
	e, _ := s.entities.GetPtr(id)
	e.javaPlayer = other
	check(false, true, "replaced owner")
	e.javaPlayer = q
	check(true, true, "owner restored")
}

func TestWaypointMemberInputs(t *testing.T) {
	s, players := motionPlayers(t, 73, true)
	q := players[8]
	m := s.wpMotion
	a := &m.peers[m.slot[q]]
	id := q.entityID.Load()
	e, _ := s.entities.GetPtr(id)
	if !wpDefaultRanges {
		t.Fatal("check default ranges against current attributes")
	}
	check := func(want bool, reason string) {
		t.Helper()
		full := s.wpViewForBody(q, id, e) == a.view && s.wpSourceOf(e, nil) == a.source
		if fast := s.wpMatchesPeer(a, q, e); fast != want || full != want || s.wpSameInputs(m) != want {
			t.Fatalf("%s full=%v indexed=%v want=%v", reason, full, fast, want)
		}
	}
	check(true, "initial")
	e.UUID[0] ^= 2
	check(false, "changed UUID")
	e.UUID[0] ^= 2
	e.firstTick = true
	check(true, "active players have no first tick delay")
	e.firstTick = false
	x, y, z, _, _, _ := q.Pos()
	q.setPos(x, y+.03, z, 0, 0, true)
	check(false, "same block")
	q.setPos(x, y, z, 0, 0, true)
	before := q.info.ViewDistance
	q.info.ViewDistance = 2
	check(false, "radius")
	q.info.ViewDistance = before
	for _, name := range []string{"waypoint_receive_range", "waypoint_transmit_range"} {
		e.AttrBase = map[string]float64{name: 6e7}
		check(true, name+" explicit default")
		e.AttrMods = map[string]map[string]attrMod{name: {"test:range": {value: -5}}}
		check(false, name+" modified")
		e.AttrBase[name] = 6e7 + 5
		check(true, name+" compensated")
		e.AttrMods = nil
		e.AttrBase = nil
	}
	e.AttrBase = map[string]float64{"movement_speed": .1}
	check(true, "unrelated override")
	e.AttrBase = nil
	prior := e.Type
	e.Type = mustEntityType("pig")
	check(false, "non-player type")
	e.Type = prior
	check(true, "restored")
}
