package world

import (
	"sync"
	"testing"
)

func TestShardWritesVisibleToMixedOperations(t *testing.T) {
	w := New(nil, 8)
	t.Cleanup(w.Stop)
	var workers sync.WaitGroup
	for i := range 8 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			low := Pos{X: i - 4, Y: 64, Z: i + 13}
			high := Pos{X: low.X, Y: 70, Z: low.Z}
			w.SetBlock(low, Stone)
			positions := []Pos{high, low}
			var sparse [2]Block
			var column [7]Block
			for tick := range 24 {
				state, wantTop := Stone, high.Y
				if tick%2 == 1 {
					state, wantTop = Air, low.Y
				}
				w.SetBlock(high, state)
				if got := w.GetBlock(high); got != state {
					t.Errorf("read at %v after write %d = %d, want %d", high, tick, got, state)
					return
				}
				w.ReadBlocks(positions, sparse[:])
				if sparse != [2]Block{state, Stone} {
					t.Errorf("sparse read at %v after write %d = %v, want [%d %d]", high, tick, sparse, state, Stone)
					return
				}
				w.FillBox(low, high, column[:])
				if column != [7]Block{Stone, Air, Air, Air, Air, Air, state} {
					t.Errorf("column read at %v after write %d = %v", high, tick, column)
					return
				}
				if got := w.TopMotionBlocking(high.X, high.Z, low.Y, high.Y); got != wantTop {
					t.Errorf("top at %v after write %d = %d, want %d", high, tick, got, wantTop)
					return
				}
				if got, exists := w.Snapshot()[high]; got != state || !exists {
					t.Errorf("snapshot at %v after write %d = %d (present %t), want stored %d", high, tick, got, exists, state)
					return
				}
			}
		}()
	}
	workers.Wait()

	restored := Pos{X: -4, Y: 69, Z: 13}
	w.Restore(map[Pos]Block{restored: Grass})
	if got := w.GetBlock(restored); got != Grass {
		t.Errorf("point read after restore = %d, want grass", got)
	}
	if got := w.TopMotionBlocking(restored.X, restored.Z, 64, 70); got != restored.Y {
		t.Errorf("top after restore = %d, want %d", got, restored.Y)
	}
	if snapshot := w.Snapshot(); len(snapshot) != 1 || snapshot[restored] != Grass {
		t.Errorf("overrides after restore = %v, want only %v as grass", snapshot, restored)
	}
}
