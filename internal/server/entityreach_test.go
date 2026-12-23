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
