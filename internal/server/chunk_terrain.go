package server

import (
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"

	"mc-go/api/registry"
	"mc-go/internal/world"
)

type chunkTerrainKey struct {
	cx, cz int
}

// Reuse only the encoded heightmaps and sections. Lighting can spill
// over from adjacent columns. Block entity data can change without a
// block write. Both are captured afresh for every recipient.
type chunkTerrainCache struct {
	mu      sync.Mutex
	slots   int64
	entries map[chunkTerrainKey]*chunkTerrainEntry
	order   []chunkTerrainKey
	head    int
}

// The slot budget allows for one revision table even across a bulk
// reload, map and entry overhead, a biome key and a detached prefix.
const (
	chunkTerrainSlotBytes    = 64 << 10
	chunkTerrainPayload      = 30 << 10
	defaultChunkTerrainBytes = 32 << 20
)

func terrainSlots(configured, limit int64) int64 {
	if configured < 0 {
		return 0
	}
	if configured == 0 {
		configured = defaultChunkTerrainBytes
		if limit > 0 && limit < 1<<62 {
			configured = limit / 128
		}
	}
	return configured / chunkTerrainSlotBytes
}

type chunkTerrainEntry struct {
	cx, cz, minY, height int
	stamp                world.ColumnStamp
	mapping              *registry.BlockMapping
	biome                int32
	biomes               []int32
	output               *terrainResult
}

// A worker can publish only to its original slot's result. Replacing
// the key disconnects any previous job, even one still running. The
// worker never has a reference to the cache, server or world.
type terrainResult struct {
	limit int
	data  atomic.Pointer[[]byte]
}

func (r *terrainResult) publish(prefix []byte) {
	if r == nil || len(prefix) > r.limit || r.data.Load() != nil {
		return
	}
	saved := make([]byte, len(prefix))
	copy(saved, prefix)
	r.data.CompareAndSwap(nil, &saved)
}

func (c *chunkTerrainCache) clear() {
	c.mu.Lock()
	c.entries = nil
	c.order = nil
	c.head = 0
	c.mu.Unlock()
}

// The simulation owner asks before reading the blocks. On a miss it
// captures the ordinary immutable snapshot. Two simultaneous requests
// can encode independently. A hit never waits for an earlier job.
func (s *Server) prepareChunkTerrain(w *world.World, snap *chunkSnapshot) {
	slots := terrainSlots(s.ChunkTerrainCacheBytes, debug.SetMemoryLimit(-1))
	c := &s.chunkTerrain
	c.mu.Lock()
	defer c.mu.Unlock()
	if slots != c.slots {
		c.slots = slots
		c.entries = nil
		c.order = nil
		c.head = 0
	}
	if slots == 0 || s.shuttingDown.Load() || snap.bedType >= 0 {
		return
	}
	limit := min(chunkTerrainPayload-4*len(snap.biomes), snap.height*256*4)
	if limit <= 0 {
		return
	}
	x, z := snap.cx, snap.cz
	key := chunkTerrainKey{cx: x, cz: z}
	e, exists := c.entries[key]
	if e != nil && e.cx == x && e.cz == z && e.minY == snap.minY && e.height == snap.height && e.mapping == snap.mapping && e.biome == snap.biome && e.stamp.Current(w) && slices.Equal(e.biomes, snap.biomes) {
		if p := e.output.data.Load(); p != nil {
			snap.terrain = *p
		} else {
			snap.publishTerrain = e.output
		}
		return
	}
	if c.entries == nil {
		c.entries = make(map[chunkTerrainKey]*chunkTerrainEntry)
	}
	if !exists {
		if int64(len(c.entries)) >= slots {
			evict := c.order[c.head]
			delete(c.entries, evict)
			c.order[c.head] = key
			c.head++
			if c.head == len(c.order) {
				c.head = 0
			}
		} else {
			c.order = append(c.order, key)
		}
	}
	result := &terrainResult{limit: limit}
	c.entries[key] = &chunkTerrainEntry{
		cx: x, cz: z, minY: snap.minY, height: snap.height,
		stamp:   w.StampColumns(16*x, 16*z, 16*x+15, 16*z+15),
		mapping: snap.mapping, biome: snap.biome, biomes: slices.Clone(snap.biomes),
		output: result,
	}
	snap.publishTerrain = result
}
