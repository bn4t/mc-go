package server

import (
	"math/rand/v2"
	"sync"
	"testing"

	"mc-go/internal/world"
)

// Use an independent byte per section as a reference. Include more than
// two words, sparse entries and truncated views of a taller dimension.
func TestRandomSectionMask(t *testing.T) {
	rng := rand.New(rand.NewPCG(1000, 64))
	for _, height := range []int{1, 16, 24, 63, 64, 65, 70, 128, 129, 193} {
		row := make(sectionRow, (height+63)/64)
		ref := make([]uint8, height)
		for i := range height {
			ref[i] = secFlagsKnown
			row.store(i, ref[i])
		}
		check := func(start, end int, flag uint8, cold bool) {
			t.Helper()
			want, warm := end, false
			for i := start; i < end; i++ {
				var entry uint8
				if i < len(ref) {
					entry = ref[i]
				}
				if entry&flag != 0 || cold && entry == 0 {
					want = i
					warm = entry != 0
					break
				}
			}
			at, known := nextSectionWithFlag(row, start, end, flag, cold)
			if at != want || known != warm {
				t.Fatalf("height %d start %d end %d flag %d cold %v got %d/%v want %d/%v", height, start, end, flag, cold, at, known, want, warm)
			}
		}
		for step := range 800 {
			i := rng.IntN(height)
			if step != 0 {
				flags := []uint8{0, secFlagsKnown, secFlagsKnown | secTickable, secFlagsKnown | secOpaque, secFlagsKnown | secTickable | secOpaque}[rng.IntN(5)]
				row.store(i, flags)
				ref[i] = flags
			}
			if row.flags(i) != ref[i] || row.flags(-1) != 0 || row.flags(height) != 0 {
				t.Fatal("flag read", height, i)
			}
			for _, flag := range []uint8{0, secTickable, secOpaque, secTickable | secOpaque} {
				for _, cold := range []bool{false, true} {
					check(0, height, flag, cold)
					check(i, i+rng.IntN(height+70-i), flag, cold)
				}
			}
		}
	}
}

func TestRandomSectionMaskEdits(t *testing.T) {
	const count = 130
	d := columnFactsDimension(t, dimNether, -64, count*16, func(world.Pos) world.Block { return world.Air })
	d.skylight = false
	s := columnFactsServer(d)
	key := randSectionKey{dim: d.name, x: -8, z: 2}
	ck := [2]int{key.x, key.z}
	for i := range count {
		key.y = i
		s.cacheSectionFlags(d, key, 0)
	}
	if !s.joinColumnFactsWarmOwned(d, ck) {
		t.Fatal("missing last partial mask")
	}
	for _, i := range []int{0, 1, 63, 64, 65, 127, 128, 129} {
		key.y = i
		s.cacheSectionFlags(d, key, secOpaque|secTickable)
		if sec, warm := s.nextOpaqueSection(key, count); sec != i || !warm {
			t.Fatal("missing opaque section", i)
		}
		s.invalidateRandomTickSection(d, world.Pos{X: ck[0] * 16, Y: d.minY + i*16, Z: ck[1] * 16})
		if s.joinColumnFactsWarmOwned(d, ck) {
			t.Fatal("forgot invalidation", i)
		}
		if sec, warm := s.nextOpaqueSection(key, count); sec != i || warm {
			t.Fatal("missing cold section", i)
		}
		if f, warm := s.sectionFlagsWarm(key); f != 0 || warm {
			t.Fatal("stale classification", i)
		}
		s.cacheSectionFlags(d, key, 0)
		if sec, _ := s.nextOpaqueSection(key, count); sec != count {
			t.Fatal("stale opacity", i)
		}
		if !s.joinColumnFactsWarmOwned(d, ck) {
			t.Fatal("lost neighbor", i)
		}
	}
}

func TestRandomSectionMaskReaders(t *testing.T) {
	d := columnFactsDimension(t, dimOverworld, -64, 80*16, func(world.Pos) world.Block { return world.Air })
	s := columnFactsServer(d)
	key := randSectionKey{dim: d.name, y: 64}
	s.cacheSectionFlags(d, key, secTickable)
	column := s.randColumns[key.column()]
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			for range 200 {
				sec, warm := s.nextRandomTickSection(column, 64, 80, true)
				if sec != 64 {
					t.Errorf("section %d warm %t", sec, warm)
					return
				}
				s.nextOpaqueSection(key, 80)
				s.sectionFlagsWarm(key)
			}
		})
	}
	for range 200 {
		s.invalidateRandomTickSection(d, world.Pos{Y: d.minY + 64*16})
		s.cacheSectionFlags(d, key, secTickable|secOpaque)
	}
	wg.Wait()
}
