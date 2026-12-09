package world

import "testing"

func TestSectionAirOccupancyRestoreAndStop(t *testing.T) {
	w := NewGen(nil, 2, func(Pos) Block { return Air })
	t.Cleanup(w.Stop)
	pos := Pos{X: -16, Y: -16, Z: -16}
	solid := Pos{X: -1, Y: -1, Z: -1}
	w.SetBlock(pos, caveAirBlock)
	if got := w.GetBlock(pos); got != Air {
		t.Fatalf("read in an all-air section = %v, want air", got)
	}
	w.SetBlock(solid, Stone)
	if got := w.GetBlock(pos); got != caveAirBlock {
		t.Fatalf("read after a solid write = %v, want cave air", got)
	}
	w.Restore(map[Pos]Block{pos: caveAirBlock})
	if got := w.GetBlock(pos); got != Air {
		t.Fatalf("read after dropping the solid override = %v, want air", got)
	}
	w.Stop()
	w.SetBlock(solid, Stone)
	if got := w.GetBlock(pos); got != caveAirBlock {
		t.Fatalf("read with a solid override in a stopped world = %v, want cave air", got)
	}
}
