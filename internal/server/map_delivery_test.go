package server

import (
	"slices"
	"testing"
)

func TestMapCarrierMarkerOrder(t *testing.T) {
	makeCarrier := func(id, pos int32) *Session {
		s := &Session{carriedMaps: map[int32]*carriedMapView{12: {markerOrder: int(pos)}, 13: {markerOrder: int(id)}}}
		s.entityID.Store(id)
		return s
	}
	first, third := makeCarrier(7, 1), makeCarrier(5, 3)
	arrival, other := makeCarrier(2, 0), makeCarrier(1, 0)
	sessions := []*Session{arrival, third, other, first}
	sortMapCarriers(sessions, 12)
	if !slices.Equal(sessions, []*Session{first, third, other, arrival}) {
		t.Fatal("arrival displaced an existing marker or tied out of order")
	}
	sortMapCarriers(sessions, 13)
	if !slices.Equal(sessions, []*Session{other, arrival, third, first}) {
		t.Fatal("two maps shared a marker list")
	}
	first.carriedMaps[12] = &carriedMapView{}
	arrival.carriedMaps[12].markerOrder = 4
	other.carriedMaps[12].markerOrder = 2
	sortMapCarriers(sessions, 12)
	if !slices.Equal(sessions, []*Session{other, third, arrival, first}) {
		t.Fatal("returning carrier retained its old marker position")
	}
}

func TestCarriedMapDeliveryClock(t *testing.T) {
	var a, b carriedMapView
	original := []mapInventoryMarker{{kind: "minecraft:player", x: 4}}
	turned := []mapInventoryMarker{{kind: "minecraft:player", x: 4, rotation: 8}}
	if !a.due(original) || !a.due(original) {
		t.Fatal("undelivered first frame suppressed")
	}
	a.delivered()
	for range 13 {
		if a.due(slices.Clone(original)) {
			t.Fatal("unchanged view scheduled")
		}
	}
	if a.due(turned) {
		t.Fatal("turn sent early")
	}
	if !b.due(turned) {
		t.Fatal("new viewer inherited an existing viewer's clock")
	}
	b.delivered()
	for i := range 3 {
		if a.due(original) || b.due(turned) {
			t.Fatalf("early marker packet at %d", i)
		}
	}
	if !a.due(original) || !a.due(original) || b.due(turned) {
		t.Fatal("expected pending update only on first viewer")
	}
	a.delivered()
	if a.due(original) || b.due(turned) {
		t.Fatal("repeated a delivered packet")
	}
}

func TestCarriedMapTargets(t *testing.T) {
	var ms mapStore
	id := ms.putLocked(freshMapData("minecraft:overworld", 0, 0, 2, true, true))
	add := func(key, kind string, x float64) {
		t.Helper()
		decorations, ok := mapDecorations(map[string]any{key: map[string]any{"type": kind, "x": x, "z": float64(224), "rotation": float32(180)}})
		if !ok {
			t.Fatal("invalid test decoration", kind)
		}
		ms.addItemMarkers(id, decorations)
	}
	add("+", "minecraft:trial_chambers", 0)
	first, _ := ms.get(id)
	want := mapTarget{"+", mapInventoryMarker{"minecraft:trial_chambers", 161, 16, 8}}
	if !first.isExplorationMap() || !slices.Equal(first.targets, []mapTarget{want}) {
		t.Fatalf("first marker %v", first.targets)
	}
	add("+", "minecraft:mansion", 4)
	add("extra", "minecraft:red_x", -2000)
	after, _ := ms.get(id)
	if len(first.targets) != 1 || len(after.targets) != 2 || after.targets[0] != want || after.targets[1].marker.x != 128 {
		t.Fatalf("detached markers %v -> %v", first.targets, after.targets)
	}
	if ms.dirty[id].targets != nil {
		t.Fatal("runtime targets entered a pending native save")
	}
	normal := freshMapData("minecraft:overworld", 0, 0, 2, true, false)
	id = ms.putLocked(normal)
	add("extra", "minecraft:trial_chambers", -2000)
	add("x", "minecraft:red_x", 4)
	md, _ := ms.get(id)
	if md.isExplorationMap() || len(md.targets) != 1 || md.targets[0].key != "x" {
		t.Fatalf("ordinary marker set %v", md.targets)
	}
}
