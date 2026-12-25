package server

import (
	"bytes"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestSignLineTypesRoundTrip(t *testing.T) {
	s := New("unused")
	s.WorldDir = filepath.Join(t.TempDir(), "world")
	s.DataPath = filepath.Join(t.TempDir(), "signs.json")
	d := s.dims[dimOverworld]
	pos := world.Pos{X: -3, Y: -60, Z: 17}
	block, ok := world.BlockState("oak_sign")
	if !ok {
		t.Fatal("missing sign")
	}
	d.w.SetBlock(pos, block)
	literal := `{text:"literal",color:"blue"}`
	styled := map[string]any{"text": "literal", "color": "blue"}
	original := snbtListValue([]any{literal, styled, "", "plain"})
	alternate := snbtListValue([]any{styled, literal, map[string]any{"translate": "hint"}, ""})
	front := map[string]any{"messages": original, "filtered_messages": alternate, "color": "lime", "has_glowing_text": int8(1)}
	s.restoreBlockEntity(d, map[string]any{"id": "minecraft:sign", "x": int32(-3), "y": int32(-60), "z": int32(17), "front_text": front})
	verify := func(label string, srv *Server) {
		t.Helper()
		st, ok := srv.signAt(srv.dims[dimOverworld], pos)
		if !ok {
			t.Fatalf("%s: missing sign", label)
		}
		v, err := nbt.ReadUnnamed(bytes.NewReader(signNBT(st)))
		m, _ := v.(map[string]any)
		if err != nil || !reflect.DeepEqual(m["front_text"], front) {
			t.Fatalf("%s: %v %#v, want %#v", label, err, m["front_text"], front)
		}
		side := signSideOf(st, true)
		if !side.selected(false).editable() || side.selected(true).editable() {
			t.Fatalf("%s: wrong edit access", label)
		}
		// Typed braces are always text. The second line has a style from the sign.
		got := side.edited([4]string{literal, literal}, false).nbt()
		want := snbtListValue([]any{literal, map[string]any{"text": literal, "color": "blue"}, "", ""})
		if !reflect.DeepEqual(got["messages"], want) || got["filtered_messages"] != nil || got["color"] != "lime" || got["has_glowing_text"] != int8(1) {
			t.Fatalf("%s: edited %#v, want %#v", label, got, want)
		}
		if !reflect.DeepEqual(side.nbt(), front) {
			t.Fatalf("%s: edit modified snapshot", label)
		}
	}
	verify("source", s)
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
	verify("native", cold)
	other := New("unused")
	other.DataPath = s.DataPath
	if err := other.LoadServerData(); err != nil {
		t.Fatal(err)
	}
	verify("json", other)
}
