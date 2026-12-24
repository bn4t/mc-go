package server

import (
	"testing"

	"mc-go/internal/data"
	"mc-go/internal/protocol"
)

// Compare every default definition with the parent/display flags
// captured independently in the Update Advancements packet.
func TestAdvancementTabDefaultRegistry(t *testing.T) {
	s := &Server{}
	roots := 0
	for key, raw := range data.AdvDefWire {
		r := protocol.NewPacketReader(raw)
		id, err := r.String()
		if err != nil || id != key {
			t.Fatalf("definition %q key %q: %v", id, key, err)
		}
		parent, err := r.Bool()
		if err != nil {
			t.Fatal(err)
		}
		if parent {
			if _, err := r.String(); err != nil {
				t.Fatal(err)
			}
		}
		display, err := r.Bool()
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		if !parent && display {
			want = id
			roots++
		}
		if got, ok := s.resolveAdvancementTab(id); !ok || got != want {
			t.Fatalf("default %s got %q known %t want %q", id, got, ok, want)
		}
	}
	if roots == 0 {
		t.Fatal("no displayed roots")
	}
	t.Logf("%d built-in definitions, %d displayed roots", len(data.AdvDefWire), roots)
}

func TestAdvancementTabsAreServerLocal(t *testing.T) {
	const key = "minecraft:story/root"
	custom := &Server{advancementPack: &advancementRegistry{entries: map[string]*advMeta{
		key:             {},
		"custom:secret": {hasDisplay: true, hidden: true},
		"custom:orphan": {hasDisplay: true, parent: "custom:missing"},
	}}}
	plain := &Server{}
	for _, tc := range []struct {
		s        *Server
		id, want string
		known    bool
	}{
		{custom, key, "", true}, {plain, key, key, true},
		{custom, "custom:secret", "custom:secret", true},
		{custom, "custom:orphan", "", true},
		{custom, "custom:missing", "", false},
		{plain, "custom:secret", "", false},
	} {
		if got, ok := tc.s.resolveAdvancementTab(tc.id); got != tc.want || ok != tc.known {
			t.Errorf("tab %s got %q,%t want %q,%t", tc.id, got, ok, tc.want, tc.known)
		}
	}
}
