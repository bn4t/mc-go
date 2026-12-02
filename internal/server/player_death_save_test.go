package server

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPlayerLastDeathLocationSaveRoundTrip(t *testing.T) {
	native := map[string]any{"dimension": dimNether, "pos": []int32{0, 0, 0}}
	saved := playerFromDat(map[string]any{"LastDeathLocation": native})
	data, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	var restored playerPersist
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}

	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "DeathCodec", 8.5, -60, 8.5)
	var snapshot, live any
	s.simulationAction(func() {
		s.savedPlayersMu.Lock()
		s.rememberPlayerLocked(sess.getName(), restored)
		s.savedPlayersMu.Unlock()
		s.applySavedPlayer(sess)
		snapshot = playerDatCompound(snapshotPlayer(sess))["LastDeathLocation"]
		live = playerSaveMap(sess, s.gameTime(), s.entities)["LastDeathLocation"]
	})
	if !reflect.DeepEqual(snapshot, native) || !reflect.DeepEqual(live, native) {
		t.Fatalf("native snapshot = %#v, live view = %#v, want %#v", snapshot, live, native)
	}
}

func TestPlayerLastDeathLocationOmittedWithoutPosition(t *testing.T) {
	for _, input := range []any{nil, map[string]any{"dimension": dimNether, "pos": []int32{1, 2}}} {
		p := playerFromDat(map[string]any{"LastDeathLocation": input})
		if _, exists := playerDatCompound(p)["LastDeathLocation"]; exists {
			t.Errorf("location %#v was written to native save", input)
		}
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		if _, exists := fields["last_death_location"]; exists {
			t.Errorf("location %#v was written to compact save", input)
		}
	}
}
