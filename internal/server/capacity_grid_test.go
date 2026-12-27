package server

import (
	"fmt"
	"math"
	"testing"
)

// Keep a square grid inside each group. The pitch between groups
// leaves their view windows disjoint during movement, including seams.
// All players still use the same listener, world, clock and locator.
type capacityGrid struct {
	size, width, across, gap, pitch int
}

func newCapacityGrid(n, size, gap, view int) (capacityGrid, bool) {
	if size == 0 {
		size = n
	}
	if size < 2 || n < size || n%size != 0 {
		return capacityGrid{}, false
	}
	side := func(n int) int { return int(math.Ceil(math.Sqrt(float64(n)))) }
	g := capacityGrid{size: size, width: side(size), across: side(n / size), gap: gap}
	// Round the span between extreme homes up to whole columns.
	// The tracker reaches view+1 columns. Allow each extreme player
	// one more column for travel, then separate the two windows.
	span := ((g.width-1)*gap + 15) / 16
	g.pitch = 16 * (span + 2*(view+2) + 1)
	return g, true
}

func (g capacityGrid) home(i int) (int, int32, int32) {
	group, local := i/g.size, i%g.size
	x := 8 + local%g.width*g.gap + group%g.across*g.pitch
	z := 8 + local/g.width*g.gap + group/g.across*g.pitch
	return group, int32(x), int32(z)
}

// Movement packets should never bridge the deliberately separate
// groups. Global updates such as locator packets are not movement.
func (c *capacityClient) observePeer(id int32) error {
	if who := c.peers[id]; who != nil {
		if who.group != c.group {
			return fmt.Errorf("%s received movement of %s across groups %d and %d", c.name, who.name, c.group, who.group)
		}
		c.moves.Add(1)
		who.seen.Store(true)
	}
	return nil
}

func TestCapacityGrid(t *testing.T) {
	for _, size := range []int{-2, 1, 3, 13} {
		if _, ok := newCapacityGrid(10, size, 16, 2); ok {
			t.Fatal("accepted invalid size", size)
		}
	}
	for _, n := range []int{2, 3, 5, 8, 160, 512, 1000, 16384} {
		g, ok := newCapacityGrid(n, 0, 16, 2)
		if !ok {
			t.Fatal("invalid default")
		}
		width := int(math.Ceil(math.Sqrt(float64(n))))
		for i := range n {
			group, x, z := g.home(i)
			if group != 0 || x != int32(8+16*(i%width)) || z != int32(8+16*(i/width)) {
				t.Fatal("default layout changed", n, i, group, x, z)
			}
		}
	}
}

func TestCapacityGridWindows(t *testing.T) {
	for _, tc := range []struct{ n, size, gap, view int }{{1000, 2, 16, 2}, {1000, 8, 16, 2}, {36, 9, 6, 3}, {35, 5, 30, 2}, {14, 7, 510, 32}} {
		g, ok := newCapacityGrid(tc.n, tc.size, tc.gap, tc.view)
		if !ok {
			t.Fatal(tc)
		}
		homes := map[[2]int32]bool{}
		columns := map[[2]int]int{}
		for i := range tc.n {
			group, x, z := g.home(i)
			k := [2]int32{x, z}
			if group != i/tc.size || homes[k] {
				t.Fatal("group or position", tc, i, k)
			}
			homes[k] = true
			neighbor := false
			for j := group * tc.size; j < (group+1)*tc.size; j++ {
				if j == i {
					continue
				}
				_, px, pz := g.home(j)
				if math.Hypot(float64(x-px), float64(z-pz)) <= float64(tc.view*16-2) {
					neighbor = true
					break
				}
			}
			if !neighbor {
				t.Fatal("no visible peer", tc, i)
			}
			r := tc.view + 2
			for cx := int(x>>4) - r; cx <= int(x>>4)+r; cx++ {
				for cz := int(z>>4) - r; cz <= int(z>>4)+r; cz++ {
					key := [2]int{cx, cz}
					if other, ok := columns[key]; ok && other != group {
						t.Fatal("overlap", tc, key, other, group)
					}
					columns[key] = group
				}
			}
		}
	}
}

func TestCapacityGroupMovement(t *testing.T) {
	a, b := &capacityClient{name: "A", group: 0}, &capacityClient{name: "B", group: 1}
	a.peers = map[int32]*capacityClient{2: b}
	if a.observePeer(2) == nil || b.seen.Load() || a.moves.Load() != 0 {
		t.Fatal("accepted movement from another group")
	}
	b.group = 0
	if err := a.observePeer(2); err != nil || !b.seen.Load() || a.moves.Load() != 1 {
		t.Fatal("missing peer movement", err)
	}
	if err := a.observePeer(3); err != nil || a.moves.Load() != 1 {
		t.Fatal("unexpected player identity", err)
	}
}
