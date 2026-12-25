package server

import (
	"bytes"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestSignFilteredTextSaves(t *testing.T) {
	s := New("unused")
	s.WorldDir = filepath.Join(t.TempDir(), "world")
	s.DataPath = filepath.Join(t.TempDir(), "state.json")
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 5, Y: -60, Z: 6}
	b, ok := world.BlockState("oak_hanging_sign")
	if !ok {
		t.Fatal("missing hanging sign")
	}
	d.w.SetBlock(pos, b)
	list := func(s string) nbt.List { return nbt.List{Elem: nbt.TagString, Items: []any{s, "", "", ""}} }
	front := map[string]any{"messages": list("Visible"), "filtered_messages": list(""), "color": "blue", "has_glowing_text": int8(1)}
	back := map[string]any{"messages": list(""), "filtered_messages": list("Alternative"), "color": "red", "has_glowing_text": int8(0)}
	want := map[string]any{"front_text": front, "back_text": back, "is_waxed": int8(1)}
	s.restoreBlockEntity(d, map[string]any{"id": "minecraft:hanging_sign", "x": int32(5), "y": int32(-60), "z": int32(6), "front_text": front, "back_text": back, "is_waxed": int8(1)})
	verify := func(label string, srv *Server) {
		t.Helper()
		st, ok := srv.signAt(srv.dims[dimOverworld], pos)
		if !ok {
			t.Fatalf("%s: missing sign", label)
		}
		tag, err := nbt.ReadUnnamed(bytes.NewReader(signNBT(st)))
		if err != nil || !reflect.DeepEqual(tag, want) {
			t.Fatalf("%s: %v %#v, want %#v", label, err, tag, want)
		}
		for _, filter := range []bool{false, true} {
			if signSideHasText(signSideOf(st, true), filter) == filter || signSideHasText(signSideOf(st, false), filter) != filter {
				t.Fatalf("%s: wrong visibility with filter %t", label, filter)
			}
		}
	}
	verify("live", s)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveServerData(); err != nil {
		t.Fatal(err)
	}
	cold := New("unused")
	cold.WorldDir = s.WorldDir
	if err := cold.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	verify("world", cold)
	compact := New("unused")
	compact.DataPath = s.DataPath
	if err := compact.LoadServerData(); err != nil {
		t.Fatal(err)
	}
	verify("json", compact)
}

func TestSignFilteredTextDefaults(t *testing.T) {
	messages := nbt.List{Elem: nbt.TagString, Items: []any{"Leaf", "A", "", ""}}
	bad := nbt.List{Elem: nbt.TagString, Items: []any{"Only one"}}
	for _, alt := range []any{nil, bad, messages} {
		m := signSideFromNBT(map[string]any{"messages": messages, "filtered_messages": alt, "has_glowing_text": int8(1), "color": "unknown"}).nbt()
		if !reflect.DeepEqual(m, map[string]any{"messages": messages, "has_glowing_text": int8(1), "color": "black"}) {
			t.Fatalf("fallback: %#v", m)
		}
	}
	got := signSideFromNBT(map[string]any{"messages": bad, "filtered_messages": messages, "has_glowing_text": int8(1), "color": "red"})
	if !reflect.DeepEqual(got, signSideStyled{}) {
		t.Fatalf("short messages: %#v", got)
	}
}
