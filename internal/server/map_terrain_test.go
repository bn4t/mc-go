package server

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/world"
)

// A fresh scale-zero map at the measured position starts with one
// transparent column. No change to the first immutable plane may leak
// through the second update.
func TestHeldMapSurface(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	md := freshMapData(dimOverworld, 0, 0, 0, true, true)
	frame := func(step int) mapBounds {
		t.Helper()
		c := mapCanvas{mapData: md}
		c.paint(s, d, 8.5, .5, uint8(step))
		md = c.mapData
		return c.changed
	}
	check := func(want string) {
		t.Helper()
		if got := fmt.Sprintf("%x", sha256.Sum256(md.colors)); got != want {
			t.Fatalf("pixel hash %s want %s", got, want)
		}
	}
	if changed := frame(1); changed != (mapBounds{1, 0, 128, 128}) {
		t.Fatalf("first update %+v", changed)
	}
	first := md.colors
	if len(first) != mapColorCount || first[0] != 0 || first[1] != 5 {
		t.Fatal("incorrect first frame")
	}
	for n := 2; n < 16; n++ {
		if b := frame(n); b != (mapBounds{}) {
			t.Fatalf("early strip at %d: %+v", n, b)
		}
	}
	if b := frame(16); b != (mapBounds{0, 0, 1, 128}) {
		t.Fatalf("western strip %+v", b)
	}
	if first[0] != 0 || md.colors[0] != 5 {
		t.Fatal("shared plane overwritten")
	}
	check("91e69faaa9b6e93a7ad72921e02f6cbac0561e7c0af1e844e9dd5008ceebd30d")
	grass := md.colors
	fill := func(x0, y0, z0, x1, y1, z1 int, b world.Block) {
		for x := x0; x <= x1; x++ {
			for y := y0; y <= y1; y++ {
				for z := z0; z <= z1; z++ {
					d.w.SetBlock(world.Pos{X: x, Y: y, Z: z}, b)
				}
			}
		}
	}
	fill(-8, -60, -8, 3, -60, 4, mustBlock(t, "stone", nil))
	fill(-7, -59, -7, -5, -59, 2, mustBlock(t, "red_wool", nil))
	fill(2, -59, 3, 2, -59, 3, mustBlock(t, "glass", nil))
	fill(12, -61, -4, 18, -61, 2, mustBlock(t, "water", nil))
	fill(14, -63, -3, 17, -62, 0, mustBlock(t, "water", nil))
	fill(7, -60, -4, 7, -60, -4, mustBlock(t, "oak_slab", map[string]string{"waterlogged": "true"}))
	var dirty mapBounds
	for n := 17; n <= 32; n++ {
		dirty.include(frame(n))
	}
	if dirty != (mapBounds{56, 56, 83, 70}) {
		t.Fatalf("combined edits %+v", dirty)
	}
	check("71e5f983c6a48f7954c65f132e34fce0a75959528f290f940c5ceeed162660a0")
	if !bytes.Equal(grass, bytes.Repeat([]byte{5}, mapColorCount)) {
		t.Fatal("changed published colors")
	}
	fill(-8, -60, -8, 3, -58, 4, world.Air)
	dirty = mapBounds{}
	for n := 33; n <= 48; n++ {
		dirty.include(frame(n))
	}
	if dirty != (mapBounds{56, 56, 68, 70}) {
		t.Fatalf("cleared area %+v", dirty)
	}
	if patch := dirty.patch(md.colors); !bytes.Equal(patch.Colors, bytes.Repeat([]byte{5}, 12*14)) {
		t.Fatal("patch not row-major green")
	}
	check("a5b127be6b9a8369aa998afe3bca250abb134cb7366b42e6b00c3478eeffc3d6")
}

func TestMapAndSpawnShareTerrain(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: -17, Y: -60, Z: 15}
	next := world.Pos{X: -18, Y: -60, Z: 15}
	check := func(p world.Pos, top int, col byte, y, depth int) {
		t.Helper()
		a, b, c := s.spawnColumnHeights(d, p.X, p.Z)
		color, at, water := s.mapColumn(d, p.X, p.Z)
		if a != top || b != top || c != top || color != col || at != y || water != depth {
			t.Fatalf("column %v: heights (%d,%d,%d) want %d, map (%d,%d,%d) want (%d,%d,%d)", p, a, b, c, top, color, at, water, col, y, depth)
		}
	}
	check(pos, -60, 1, -61, 0)
	check(next, -60, 1, -61, 0)
	d.w.SetBlock(pos, mustBlock(t, "glass", nil))
	check(pos, -59, 1, -61, 0)
	water := mustBlock(t, "water", nil)
	for i := 0; i < 4; i++ {
		d.w.SetBlock(world.Pos{X: next.X, Y: next.Y + i, Z: next.Z}, water)
	}
	if color, y, depth := s.mapColumn(d, next.X, next.Z); color != 12 || y != -57 || depth != 4 {
		t.Fatalf("first map read after mutation (%d,%d,%d)", color, y, depth)
	}
	check(next, -56, 12, -57, 4)
	check(pos, -59, 1, -61, 0)
	d.w.SetBlock(world.Pos{X: next.X, Y: -59, Z: next.Z}, world.Stone)
	check(next, -56, 12, -57, 2)
	d.w.Restore(nil)
	check(pos, -60, 1, -61, 0)
	check(next, -60, 1, -61, 0)
}

// BenchmarkHeldMap includes the first sweep of a fresh map and a full
// sixteen-phase cycle with the same terrain already cached.
func BenchmarkHeldMap(b *testing.B) {
	for _, scale := range []int32{0, 2, 4} {
		b.Run(fmt.Sprint(scale), func(b *testing.B) {
			s := New("unused")
			b.Cleanup(s.Stop)
			d := s.dims[dimOverworld]
			md := freshMapData(dimOverworld, 0, 0, scale, true, true)
			c := mapCanvas{mapData: md}
			b.Run("cold", func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					c = mapCanvas{mapData: md}
					s.naturalSpawn.cols = nil
					c.paint(s, d, 8.5, .5, 1)
				}
			})
			for i := 0; i < 16; i++ {
				c.changed = mapBounds{}
				c.paint(s, d, 8.5, .5, uint8(i))
			}
			b.Run("steady", func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					c.changed = mapBounds{}
					c.paint(s, d, 8.5, .5, uint8(i))
					if c.changed.x1 != 0 {
						b.Fatal(c.changed)
					}
				}
			})
		})
	}
}

func TestMapBoundsPacking(t *testing.T) {
	pixels := make([]byte, mapColorCount)
	for i := range pixels {
		pixels[i] = byte(3*i + i/mapSide)
	}
	original := slices.Clone(pixels)
	var box mapBounds
	if box.patch(pixels) != nil {
		t.Fatal("unchanged plane has a patch")
	}
	box.include(mapBounds{127, 127, 128, 128})
	box.include(mapBounds{124, 125, 125, 126})
	p := box.patch(pixels)
	if p.StartX != 124 || p.StartY != 125 || p.Width != 4 || p.Height != 3 || len(p.Colors) != 12 {
		t.Fatalf("edge patch %+v", p)
	}
	for i, v := range p.Colors {
		if v != pixels[(125+i/4)*128+124+i%4] {
			t.Fatalf("pixel %d", i)
		}
	}
	if !bytes.Equal(original, pixels) {
		t.Fatal("patch changed source plane")
	}
}
