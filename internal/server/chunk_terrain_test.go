package server

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	"mc-go/internal/event"
	"mc-go/internal/world"
)

func terrainTestColumn(t testing.TB) *dimension {
	t.Helper()
	w := world.New(event.New(), 4)
	t.Cleanup(w.Stop)
	d := testOverworld(w)
	d.skylight = false
	return d
}

func TestChunkTerrainChanges(t *testing.T) {
	s := &Server{ChunkTerrainCacheBytes: 4 * chunkTerrainSlotBytes}
	p := entityProfile(t, 776)
	d := terrainTestColumn(t)
	var be []clientBlockEntity
	check := func(hit bool) []byte {
		t.Helper()
		snap := captureProjectedChunkSnapshot(d, -1, 2, be, p.blocks, p, s)
		if (snap.terrain != nil) != hit || (snap.states == nil) != hit {
			t.Fatal("unexpected cache use", hit, len(snap.terrain), len(snap.states))
		}
		if snap.retainedBytes() > chunkSnapshotUpperBound(d, be) {
			t.Fatal("invalid reservation")
		}
		got, err := encodeChunkSnapshot(snap)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := encodeChunkSnapshot(captureChunkSnapshotForProfile(d, -1, 2, be, p))
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatal("cached frame differs", err)
		}
		return got
	}
	before := check(false)
	// Mutation of a writer's packet can never alter the cache.
	before[0] ^= 255
	second := check(true)
	if bytes.Equal(before, second) {
		t.Fatal("output alias")
	}
	d.blockLight.set(world.Pos{X: -1, Y: 63, Z: 32}, 14)
	lit := check(true)
	if bytes.Equal(lit, second) {
		t.Fatal("stale light")
	}
	be = []clientBlockEntity{{pos: world.Pos{X: -5, Y: 4, Z: 33}, spec: blockEntitySpec{id: 7}, nbt: []byte{10, 0}}}
	withBE := check(true)
	if bytes.Equal(lit, withBE) {
		t.Fatal("stale block entity")
	}
	be[0].nbt = []byte{10, 1, 0, 1, 'v', 1, 0}
	if bytes.Equal(withBE, check(true)) {
		t.Fatal("stale block entity fields")
	}
	d.w.SetBlock(world.Pos{X: -1, Y: 0, Z: 32}, world.Stone)
	edited := check(false)
	check(true)
	d.biomes = map[[3]int]string{{-4, d.minY >> 2, 8}: "minecraft:plains"}
	if bytes.Equal(edited, check(false)) {
		t.Fatal("stale biome")
	}
	check(true)
	d.biomes[[3]int{-4, d.minY >> 2, 8}] = "minecraft:forest"
	check(false)
	check(true)
	d.height -= 16
	check(false)
	d.minY += 16
	check(false)
	d = terrainTestColumn(t)
	check(false)
	check(true)
	s.stopChunkEncoder()
	if s.chunkTerrain.entries != nil {
		t.Fatal("cache retained")
	}
}

func TestChunkTerrainPublication(t *testing.T) {
	d := terrainTestColumn(t)
	p := entityProfile(t, 776)
	s := &Server{ChunkTerrainCacheBytes: chunkTerrainSlotBytes}
	capture := func(x int) *chunkSnapshot { return captureProjectedChunkSnapshot(d, x, 0, nil, p.blocks, p, s) }
	first := capture(0)
	again := capture(0)
	if first.publishTerrain == nil || again.publishTerrain != first.publishTerrain || first.states == nil || again.states == nil {
		t.Fatal("in-flight request waited or lost its detached input")
	}
	d.w.SetBlock(world.Pos{X: 1, Y: 21, Z: 4}, world.Dirt)
	next := capture(0)
	if next.publishTerrain == first.publishTerrain {
		t.Fatal("edited column shared publication")
	}
	fresh, err := encodeChunkSnapshot(next)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for i := range 8 {
		old := first
		if i%2 == 1 {
			old = again
		}
		group.Go(func() {
			got, err := encodeChunkSnapshot(old)
			if err != nil || bytes.Equal(got, fresh) {
				t.Errorf("delayed output: %v", err)
			}
		})
	}
	for range 10 {
		hit := capture(0)
		got, err := encodeChunkSnapshot(hit)
		if err != nil || hit.states != nil || !bytes.Equal(got, fresh) {
			t.Fatal("late completion replaced current output", err)
		}
	}
	group.Wait()
	if capture(1).states == nil || capture(0).states == nil || len(s.chunkTerrain.entries) != 1 {
		t.Fatal("collision or slot limit")
	}
	obs := entityProfile(t, 775)
	legacy := captureProjectedChunkSnapshot(d, 0, 0, nil, obs.blocks, obs, s)
	if legacy.terrain != nil || legacy.publishTerrain != nil || legacy.states == nil {
		t.Fatal("legacy bed projection requires blocks")
	}
	s.ChunkTerrainCacheBytes = -1
	if snap := capture(0); snap.terrain != nil || snap.publishTerrain != nil || len(s.chunkTerrain.entries) != 0 {
		t.Fatal("disabled cache")
	}
}

func TestChunkTerrainBudget(t *testing.T) {
	for _, tc := range []struct{ budget, limit, want int64 }{
		{-1, 1 << 30, 0}, {1, 1 << 30, 0}, {chunkTerrainSlotBytes, 1 << 30, 1},
		{0, 1 << 30, 128}, {0, 4 << 30, 512}, {0, 1 << 62, 512}, {0, 128*chunkTerrainSlotBytes - 1, 0},
	} {
		if n := terrainSlots(tc.budget, tc.limit); n != tc.want {
			t.Fatal(tc, n)
		}
	}
	r := terrainResult{limit: 4}
	r.publish([]byte{1, 2, 3, 4, 5})
	if r.data.Load() != nil {
		t.Fatal("oversize prefix")
	}
	src := []byte{1, 2, 3, 4}
	r.publish(src)
	clear(src)
	r.publish(src)
	if !bytes.Equal(*r.data.Load(), []byte{1, 2, 3, 4}) {
		t.Fatal("published prefix changed")
	}
}

func BenchmarkChunkTerrainReuse(b *testing.B) {
	p, ok := javaProfileFor(776)
	if !ok {
		b.Fatal("profile")
	}
	for _, cached := range []bool{false, true} {
		b.Run(fmt.Sprintf("cache=%t", cached), func(b *testing.B) {
			d := terrainTestColumn(b)
			s := &Server{ChunkTerrainCacheBytes: -1}
			if cached {
				s.ChunkTerrainCacheBytes = chunkTerrainSlotBytes
			}
			capture := func() *chunkSnapshot { return captureProjectedChunkSnapshot(d, 2, 3, nil, p.blocks, p, s) }
			want, err := encodeChunkSnapshot(capture())
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				snap := capture()
				got, err := encodeChunkSnapshot(snap)
				if err != nil || (snap.states == nil) != cached || !bytes.Equal(want, got) {
					b.Fatal("different output", err)
				}
			}
		})
	}
}
