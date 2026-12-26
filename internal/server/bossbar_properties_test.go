package server

import (
	"path/filepath"
	"testing"
)

func TestBossbarPropertyMasks(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	if s.SetBossbarProperties("missing", BossbarProperties{DarkenScreen: true}) || len(s.bossbars) != 0 {
		t.Fatal("created missing bar")
	}
	const id = "minecraft:flags"
	bar := &bossBar{id: id, name: "Flags", max: 100, color: "white", style: "progress"}
	s.bossbars[id] = bar
	s.bossbarOrder = []string{id}
	for before := byte(0); before < 8; before++ {
		for after := byte(0); after < 8; after++ {
			bar.flags = before
			bar.visible = (before+after)%2 == 0
			props := BossbarProperties{DarkenScreen: after&1 != 0, PlayBossMusic: after&2 != 0, CreateWorldFog: after&4 != 0}
			if changed := s.SetBossbarProperties("flags", props); changed != (before != after) || bar.flags != after {
				t.Fatalf("mask %d to %d: changed %t flags %d", before, after, changed, bar.flags)
			}
			if s.SetBossbarProperties(id, props) {
				t.Fatal("repeated update reported change")
			}
			add := s.bossbarAddPayload(bar)
			if add[len(add)-1] != after {
				t.Fatalf("add body %x, want flags %d", add, after)
			}
			record := bar.saveNBT()
			for i, key := range []string{"DarkenScreen", "PlayBossMusic", "CreateWorldFog"} {
				v, ok := record[key]
				if ok != (after&(1<<i) != 0) || ok && v != int8(1) {
					t.Fatalf("mask %d: %s = %v", after, key, v)
				}
			}
		}
	}
}

func TestBossbarPropertyRestore(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.WorldDir = filepath.Join(t.TempDir(), "world")
	const id = "test:flags"
	s.bossbars[id] = &bossBar{id: id, name: "Saved", max: 100, color: "white", style: "progress"}
	s.bossbarOrder = []string{id}
	if !s.SetBossbarProperties(id, BossbarProperties{PlayBossMusic: true, CreateWorldFog: true}) {
		t.Fatal("hidden edit lost")
	}
	if err := writeNativeBossbars(s.WorldDir, s.captureNativeBossbars()); err != nil {
		t.Fatal(err)
	}
	restored := New("unused")
	t.Cleanup(restored.Stop)
	restored.WorldDir = s.WorldDir
	if err := restored.loadNativeBossbars(); err != nil {
		t.Fatal(err)
	}
	if b := restored.findBar(id); b == nil || b.visible || b.flags != 6 {
		t.Fatalf("restored bossbar %+v", b)
	}
}
