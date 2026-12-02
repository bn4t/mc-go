package server

import (
	"encoding/json"
	"maps"
	"reflect"
	"testing"
)

func TestPlayerRespawnMetadataSaveRoundTrip(t *testing.T) {
	legacy := map[string]any{
		"dimension": dimNether,
		"pos":       []int32{0, 0, 0},
		"yaw":       float32(-34.5),
		"pitch":     float32(9.25),
		"forced":    int8(0),
	}
	want := playerRespawnPoint{Dimension: dimNether, Yaw: -34.5, Pitch: 9.25}
	p := playerFromDat(map[string]any{"respawn": legacy})
	if p.Respawn != want {
		t.Fatalf("native respawn = %+v, want %+v", p.Respawn, want)
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var compact playerPersist
	if err := json.Unmarshal(encoded, &compact); err != nil {
		t.Fatal(err)
	}
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "RespawnCodec", 8.5, -60, 8.5)
	var live playerRespawnPoint
	var position [3]float64
	var dimension string
	var snapshot, view any
	s.simulationAction(func() {
		s.savedPlayersMu.Lock()
		s.rememberPlayerLocked(sess.getName(), compact)
		s.savedPlayersMu.Unlock()
		s.applySavedPlayer(sess)
		live = sess.respawnPoint()
		position[0], position[1], position[2], _, _, _ = sess.Pos()
		dimension = sess.dimName()
		snapshot = playerDatCompound(snapshotPlayer(sess))["respawn"]
		view = playerSaveMap(sess, s.gameTime(), s.entities)["respawn"]
	})
	if live != want {
		t.Fatalf("live respawn = %+v, want %+v", live, want)
	}
	if position != [3]float64{8.5, -60, 8.5} || dimension != dimOverworld {
		t.Fatalf("respawn point displaced current pose to %v in %s", position, dimension)
	}
	canonical := maps.Clone(legacy)
	delete(canonical, "forced")
	if !reflect.DeepEqual(snapshot, canonical) || !reflect.DeepEqual(view, canonical) {
		t.Fatalf("snapshot respawn = %#v, live save view = %#v, want %#v", snapshot, view, canonical)
	}
}

func TestPlayerRespawnMetadataOmittedWithoutPoint(t *testing.T) {
	p := playerFromDat(map[string]any{"respawn": map[string]any{"dimension": dimOverworld, "pos": []int32{1, 2}}})
	if _, ok := playerDatCompound(p)["respawn"]; ok {
		t.Fatal("invalid native position produced a respawn point")
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["respawn"]; ok {
		t.Fatal("compact save has an empty respawn point")
	}
}
