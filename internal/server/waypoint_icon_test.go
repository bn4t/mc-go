package server

import (
	"encoding/json"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestWaypointSavedColors(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  int32
		ok    bool
	}{
		{int32(0), 0, true}, {int64(4294967297), 1, true}, {float32(-3.4), -3, true},
		{[]byte{1, 2, 3}, -259, true}, {[]int32{3, 7, 16}, -132624, true},
		{nbt.List{Elem: nbt.TagFloat, Items: []any{float32(-.1), float32(.7), float32(.1)}}, -1658343, true},
		{[]int64{1, 2}, 0, false}, {"blue", 0, false}, {nil, 0, false},
	} {
		got, ok := waypointSavedColor(tc.value)
		if got != tc.want || ok != tc.ok {
			t.Errorf("color %#v got %d/%v, want %d/%v", tc.value, got, ok, tc.want, tc.ok)
		}
	}
	for _, tc := range []struct {
		token string
		value int32
	}{
		{"black", 0}, {"#000000", -16777216}, {"gold", 0xffaa00}, {"#FFAA00", -22016},
	} {
		var icon waypointIcon
		icon.setColor(tc.token)
		saved := map[string]any{}
		icon.saveTo(saved)
		want := map[string]any{"style": "minecraft:default", "color": tc.value}
		if !reflect.DeepEqual(saved["locator_bar_icon"], want) || readWaypointIcon(want) != icon {
			t.Fatalf("override %s got %#v, want %#v", tc.token, saved, want)
		}
		icon.setColor("")
		icon.setStyle("minecraft:default")
		reset := map[string]any{}
		icon.saveTo(reset)
		if len(reset) != 0 || icon != (waypointIcon{}) {
			t.Fatalf("reset left %#v in %#v", icon, reset)
		}
	}
}

func TestWaypointPlayerSnapshot(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "ColorTest")
	a, b := Entity{javaPlayer: p}, Entity{javaPlayer: p}
	a.waypointIcon().setStyle("demo:flag")
	a.waypointIcon().setColor("black")
	want := waypointIcon{Style: "demo:flag", HasColor: true}
	if *b.waypointIcon() != want {
		t.Fatal("body replacement discarded the player's icon")
	}
	snap := snapshotPlayer(p)
	b.waypointIcon().setColor("red")
	if snap.LocatorIcon != want || playerFromDat(playerDatCompound(snap)).LocatorIcon != want {
		t.Fatal("native snapshot lost black or aliased a later edit")
	}
	encoded, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var restored playerPersist
	if err := json.Unmarshal(encoded, &restored); err != nil || restored.LocatorIcon != want {
		t.Fatalf("restored %#v, want %#v (%v)", restored.LocatorIcon, want, err)
	}
}
