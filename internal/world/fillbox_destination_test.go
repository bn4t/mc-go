package world

import (
	"slices"
	"sync"
	"testing"
)

func TestConcurrentFillBoxDestinations(t *testing.T) {
	gen := func(pos Pos) Block {
		if (pos.X^pos.Y^pos.Z)&1 != 0 {
			return Stone
		}
		return Dirt
	}
	w := NewGen(nil, 8, gen)
	t.Cleanup(w.Stop)

	min, max := Pos{-18, -4, -17}, Pos{3, 10, 4}
	edit := Pos{-16, 0, 0}
	w.SetBlock(edit, Air)
	var want []Block
	for y := min.Y; y <= max.Y; y++ {
		for z := min.Z; z <= max.Z; z++ {
			for x := min.X; x <= max.X; x++ {
				pos := Pos{x, y, z}
				block := gen(pos)
				if pos == edit {
					block = Air
				}
				want = append(want, block)
			}
		}
	}

	var callers sync.WaitGroup
	start := make(chan struct{})
	for worker := range 8 {
		callers.Go(func() {
			<-start
			out := make([]Block, len(want)+2)
			out[0], out[len(out)-1] = Grass, Grass
			for range 12 {
				w.FillBox(min, max, out[1:])
				if !slices.Equal(out[1:len(out)-1], want) || out[0] != Grass || out[len(out)-1] != Grass {
					t.Errorf("caller %d got incorrect column order, override or destination boundary", worker)
					return
				}
			}
		})
	}
	close(start)
	callers.Wait()
}

func TestFillBoxShortDestinationPanicsOnCaller(t *testing.T) {
	w := New(nil, 1)
	t.Cleanup(w.Stop)
	defer func() {
		if recover() == nil {
			t.Error("short FillBox destination did not panic on the caller")
		}
	}()
	var short [1]Block
	w.FillBox(Pos{}, Pos{X: 1, Y: 1}, short[:])
}
