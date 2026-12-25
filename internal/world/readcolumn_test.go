package world

import (
	"slices"
	"testing"
)

func TestReadColumnMatchesBox(t *testing.T) {
	for _, provided := range []bool{false, true} {
		var w *World
		if provided {
			w = NewProvided(nil, 3, providedFillBoxTerrain{stone: Stone})
		} else {
			w = New(nil, 3)
		}
		t.Cleanup(w.Stop)
		w.ReadColumn(Pos{X: 6000}, nil)
		if provided && w.PeekBaseChunk(375, 0) != nil {
			t.Fatal("empty read generated a chunk")
		}
		for _, pos := range []Pos{{-17, -64, -1}, {-16, -70, 16}, {15, -64, -16}, {16, -80, 15}} {
			const n = 390
			var got [n + 1]Block
			var want [n]Block
			top := pos
			top.Y += n - 1
			probe := func() {
				t.Helper()
				got[n] = Dirt
				w.ReadColumn(pos, got[:n])
				w.FillBox(pos, top, want[:])
				if !slices.Equal(got[:n], want[:]) || got[n] != Dirt {
					t.Fatalf("provided=%t, bottom=%v: column differs from box or overshot destination", provided, pos)
				}
			}
			probe()
			w.SetBlock(pos, Stone)
			w.SetBlock(top, Dirt)
			w.SetBlock(Pos{pos.X, -61, pos.Z}, Air)
			w.SetBlock(Pos{pos.X, 50, pos.Z}, Air)
			w.SetBlock(Pos{pos.X, 51, pos.Z}, Dirt)
			probe()
			w.Restore(nil)
			probe()
		}
	}
}
