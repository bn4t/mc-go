package server

import (
	"testing"

	"mc-go/internal/world"
)

// A count scan also stores sky tops. Both must match independent reads, and a
// top that is already cached stays authoritative.
func TestLightCountScanStoresIndependentSkyTops(t *testing.T) {
	stone, glass := world.BlockStateMust("stone"), world.BlockStateMust("glass")
	s := joinPrepTestServer(t, func(p world.Pos) world.Block {
		switch {
		case p.Y < -10:
			return stone
		case p.Y == 9 && p.X%5 == 0:
			return glass // non-air, but transparent to the sky
		case p.Y == p.Z&7 && p.X&3 == 1:
			return stone
		}
		return world.Air
	})
	d := s.dims[dimOverworld]
	d.lightMu.Lock()
	defer d.lightMu.Unlock()
	counts := nonEmptyCnts(d, 3, -2)
	tops := d.skyTops[[2]int{3, -2}]
	if tops == nil || *tops != chunkTops(d, 3, -2) {
		t.Fatal("fused sky tops differ from an independent scan")
	}
	for sec := range d.sections() {
		want := 0
		for y := d.minY + sec*16; y < d.minY+sec*16+16; y++ {
			for i := range 256 {
				if d.w.GetBlock(world.Pos{X: 48 + i&15, Y: y, Z: -32 + i>>4}) != world.Air {
					want++
				}
			}
		}
		if counts[sec] != want {
			t.Fatalf("section %d count=%d want %d", sec, counts[sec], want)
		}
	}
	marked := &[256]int32{7}
	d.skyTops[[2]int{8, 8}] = marked
	nonEmptyCnts(d, 8, 8)
	if d.skyTops[[2]int{8, 8}] != marked {
		t.Fatal("count scan replaced live sky tops")
	}
}
