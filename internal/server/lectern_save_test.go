package server

import (
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/world"
)

func TestLecternPageRoundTrip(t *testing.T) {
	s := New("unused")
	s.WorldDir = filepath.Join(t.TempDir(), "world")
	d := s.dims[dimOverworld]
	pos := world.Pos{X: -2, Y: -60, Z: 18}
	b, ok := world.BlockState("lectern")
	if !ok {
		t.Fatal("missing lectern")
	}
	full, ok := world.WithProperty(b, "has_book", "true")
	if !ok {
		t.Fatal("missing has_book")
	}
	d.w.SetBlock(pos, full)
	c := s.containerAt(d, pos)
	book := ItemStack{ID: world.ItemIDs["written_book"], Count: 1, BookWritten: `{author:"Scribe",title:{raw:"Log"},pages:[{raw:"Harbor"},{raw:"Lanterns"}],resolved:1b}`}
	c.slots[lecternSlot] = book
	s.lecternSetPage(&openWindow{dim: d, container: c}, pos, 1)
	s.lecternTick(d, pos)
	want, ok := s.blockEntitySaveMap(d, pos)
	if !ok || want["Page"] != int32(1) || !reflect.DeepEqual(want["Book"], itemNBT(book)) || want["Items"] != nil {
		t.Fatalf("live lectern %#v", want)
	}
	restart := func(before *Server) *Server {
		t.Helper()
		if err := before.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		next := New("unused")
		next.WorldDir = before.WorldDir
		if err := next.LoadWorld(); err != nil {
			t.Fatal(err)
		}
		return next
	}
	restored := restart(s)
	rd := restored.dims[dimOverworld]
	if got, ok := restored.blockEntitySaveMap(rd, pos); !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("reopened lectern %#v, want %#v", got, want)
	}
	// Removing the stack must also drop Page, even if the menu still
	// has a previously selected index.
	rc := restored.containerAt(rd, pos)
	rc.slots[lecternSlot] = ItemStack{}
	rd.w.SetBlock(pos, b)
	again := restart(restored)
	delete(want, "Book")
	delete(want, "Page")
	if got, ok := again.blockEntitySaveMap(again.dims[dimOverworld], pos); !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("emptied lectern %#v, want %#v", got, want)
	}
}
