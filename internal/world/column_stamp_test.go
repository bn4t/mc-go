package world

import (
	"math"
	"sync"
	"testing"
)

func TestColumnStampCoverage(t *testing.T) {
	w := New(nil, 2)
	defer w.Stop()
	other := New(nil, 1)
	defer other.Stop()
	for _, r := range [][4]int{{0, 0, 0, 0}, {-1, -1, 0, 0}, {-17, -16, -15, -12}, {-99, 31, -96, 32}, {48, 31, 63, 32}} {
		for x := r[0] >> 4; x <= r[2]>>4; x++ {
			for z := r[1] >> 4; z <= r[3]>>4; z++ {
				c := w.StampColumns(r[0], r[1], r[2], r[3])
				if !c.Current(w) || c.Current(other) {
					t.Fatalf("wrong world %v", r)
				}
				w.SetBlock(Pos{X: x*16 + 7, Y: -58, Z: z*16 + 10}, Stone)
				if c.Current(w) {
					t.Fatalf("missed edit %v in %d,%d", r, x, z)
				}
			}
		}
	}
	for _, r := range [][4]int{{1, 0, 0, 1}, {0, 1, 0, 0}, {-1, 0, 16, 0}, {0, math.MinInt, 0, math.MaxInt}} {
		c := w.StampColumns(r[0], r[1], r[2], r[3])
		if c.Current(w) {
			t.Fatalf("invalid stamp %v", r)
		}
	}
	w.SetBlock(Pos{X: -5, Y: -55, Z: 6}, Stone)
	saved := w.StampColumns(-5, 6, -5, 6)
	w.SetBlock(Pos{X: 64, Y: 1, Z: 32}, Stone)
	if !saved.Current(w) {
		t.Fatal("unrelated counter changed")
	}
	w.Restore(nil)
	if saved.Current(w) {
		t.Fatal("missed restoration")
	}
	fresh := w.StampColumns(-5, 6, -5, 6)
	if err := w.loadRegion(t.TempDir(), -64, 384, nil); err != nil {
		t.Fatal(err)
	}
	if fresh.Current(w) {
		t.Fatal("reused after region replacement")
	}
}

func TestColumnStampConcurrent(t *testing.T) {
	w := New(nil, 4)
	defer w.Stop()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 128 {
				x := i*16 - 16
				c := w.StampColumns(x-1, -1, x+1, 1)
				w.SetBlock(Pos{X: x, Y: j, Z: 0}, Stone)
				if c.Current(w) {
					t.Error("stale stamp after write")
					return
				}
			}
		})
	}
}
