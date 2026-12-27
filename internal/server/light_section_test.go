package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestLightSectionRetirement(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	lamp, ok := world.BlockStateOf("light", map[string]string{"level": "7"})
	if !ok {
		t.Fatal("missing light block")
	}
	stone := world.BlockStateMust("stone")
	set := func(p world.Pos, b world.Block) { s.setBlockAndBroadcast("Light", p, b) }
	p := world.Pos{X: 8, Y: 168, Z: 8}
	count := func(want int) {
		t.Helper()
		got := nonEmptyCnts(d, 0, 0)[skySecIdx(d, p.Y)]
		if got != want {
			t.Fatalf("stored non-air count %d, want %d", got, want)
		}
	}
	count(0)
	set(p, stone)
	count(1)
	set(p, lamp)
	count(1)
	if n := d.blockLight.len(); n != 377 || d.blockLight.get(p) != 7 {
		t.Fatalf("level 7 source across %d cells", n)
	}
	set(p, world.Air)
	if n := d.blockLight.len(); n != 0 || len(d.blockLight.secs) != 0 || blkStoring(d, p) {
		t.Fatalf("retired light grid has %d cells in %d columns", n, len(d.blockLight.secs))
	}
	count(0)
	// The neighbor still has a light layer of its own. Its cells must
	// lose the old contribution even after the source layer goes away.
	p.X = 15
	q := world.Pos{X: 16, Y: 168, Z: 8}
	anchor := world.Pos{X: 32, Y: 168, Z: 8}
	set(anchor, stone)
	if blkStoring(d, p) || !blkStoring(d, q) {
		t.Fatal("expected only the neighbor to be eligible")
	}
	set(p, lamp)
	count(1)
	if v := d.blockLight.get(q); v != 6 {
		t.Fatalf("missing boundary light: %d", v)
	}
	set(p, world.Air)
	count(0)
	if blkStoring(d, p) || !blkStoring(d, q) || d.blockLight.len() != 0 || d.blockLight.get(q) != 0 {
		t.Fatal("remaining layer retained the removed source")
	}
}
