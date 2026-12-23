package server

import "testing"

func TestEntityInteractionReach(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	player := s.entities.Spawn(&Entity{Type: mustEntityType("player"), AttrBase: map[string]float64{}, AttrMods: map[string]map[string]attrMod{}})
	sess := &Session{server: s, ver: LatestVersion()}
	sess.entityID.Store(player.ID)
	sess.setMode(GameModeSurvival)
	sess.setPos(0.5, 0, 0.5, 0, 0, true)
	stand := &Entity{Type: mustEntityType("armor_stand"), X: 6.75, Z: 0.5, Dim: dimOverworld}
	if s.withinInteractRange(sess, stand) {
		t.Fatal("allowed exact six block gap")
	}
	stand.X -= 0.001
	if !s.withinInteractRange(sess, stand) {
		t.Fatal("refused inside boundary")
	}
	stand.Small = true
	if s.withinInteractRange(sess, stand) {
		t.Fatal("small stand used full-sized box")
	}
	stand.Small = false
	player.AttrBase["entity_interaction_range"] = 1
	if s.withinInteractRange(sess, stand) {
		t.Fatal("ignored reduced reach")
	}
	player.AttrMods["entity_interaction_range"] = map[string]attrMod{"double": {value: 1, op: 2}}
	sess.setMode(GameModeCreative)
	stand.X = 9.75
	if s.withinInteractRange(sess, stand) {
		t.Fatal("allowed exact nine block gap")
	}
	stand.X -= 0.001
	if !s.withinInteractRange(sess, stand) {
		t.Fatal("creative bonus did not participate in modifier")
	}
	stand.Dim = dimNether
	if s.withinInteractRange(sess, stand) {
		t.Fatal("allowed target in another dimension")
	}
}

func TestEntityAttackReachBoundary(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	player := s.entities.Spawn(&Entity{Type: mustEntityType("player"), AttrBase: map[string]float64{}})
	sess := &Session{server: s, ver: LatestVersion()}
	sess.entityID.Store(player.ID)
	sess.setMode(GameModeSurvival)
	sess.setPos(0.5, 0, 0.5, 0, 0, true)
	// Java widens a float-sized box before subtracting its half width.
	box := [2]float64{0.6, 1.8}
	at := func(gap float64) bool {
		return sess.withinAttackRange(0.5+gap+float64(float32(0.6))/2, 0, 0.5, box)
	}
	if !at(6) || at(6.0001) {
		t.Fatal("Survival melee boundary")
	}
	sess.setMode(GameModeCreative)
	if !at(8) || at(8.0001) {
		t.Fatal("Creative melee boundary")
	}
	player.AttrBase["entity_interaction_range"] = 0
	if !at(5) || at(5.0001) {
		t.Fatal("reduced Creative melee boundary")
	}
	s.borderFor(dimOverworld).resize(6, 0)
	if at(2.5) || !at(2) {
		t.Fatal("target block border check")
	}
}

func TestAttackInvalidTarget(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, name := range []string{"arrow", "spectral_arrow", "trident", "item", "experience_orb"} {
		t.Run(name, func(t *testing.T) {
			sess := &Session{server: s, ver: LatestVersion(), sendCh: make(chan sendPkt, 8), done: make(chan struct{})}
			sess.state.Store(StatePlay)
			sess.setMode(GameModeSurvival)
			sess.setPos(0.5, 0, 0.5, 0, 0, true)
			e := s.entities.Spawn(&Entity{Type: mustEntityType(name), Dim: dimOverworld, X: 9, Y: 1.5, Z: 0.5})
			s.attackEntity(sess, e.ID)
			if sess.closing.Load() || len(sess.sendCh) != 0 {
				t.Fatal("out-of-range attack was not ignored")
			}
			e.X = 2
			s.attackEntity(sess, e.ID)
			if !sess.closing.Load() || len(sess.sendCh) != 1 {
				t.Fatal("missing disconnect")
			}
			if p := <-sess.sendCh; p.id != sess.ids().PlayDisconnect || !p.closeAfter {
				t.Fatalf("unexpected terminal packet %#x close=%t", p.id, p.closeAfter)
			}
		})
	}
}

func TestAttackTerrainAdmission(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		frames                   int
		loaded, dead, disconnect bool
	}{
		{"loading", loadedGraceFrames - 1, false, false, false},
		{"grace elapsed", loadedGraceFrames, false, false, true},
		{"loaded", 0, true, false, true},
		{"dead", 0, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := simulationTestServer(t)
			t.Cleanup(s.Stop)
			sess := entityViewer(t, s, ProtocolVersion, "AttackReady")
			s.simulationAction(func() {
				sess.beginTerrainLoad(s.TickCount())
				sess.terrainGraceFrames = tc.frames
				sess.loaded.Store(tc.loaded)
				sess.dead = tc.dead
				s.handleAttack(sess, attackPacket(t, sess.entityID.Load()))
				if sess.closing.Load() != tc.disconnect {
					t.Fatalf("self attack closing=%t want %t", sess.closing.Load(), tc.disconnect)
				}
			})
		})
	}
}
