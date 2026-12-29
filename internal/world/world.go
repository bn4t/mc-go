package world

import (
	"sync"
	"sync/atomic"
	"time"

	"mc-go/api/registry"
	"mc-go/internal/event"
)

// Block is a catalog-local canonical state handle. The initial builtin
// order preserves the generated behavior tables; adapters must map handles
// to their protocol numeric IDs. Persist canonical StateKey identities.
type Block = registry.BlockStateID

// Pos is an absolute block position.
type Pos struct{ X, Y, Z int }

// World partitions block overrides among N locked shards and has a 20 TPS
// tick coordinator. Each shard services bulk operations on its own worker.
//
// New starts the shard workers. Start adds the 20 TPS tick loop, and
// Stop halts both. Call Start once. Stop is idempotent.
type World struct {
	bus      *event.Bus
	shards   []*shard
	gen      func(Pos) Block
	biome    string
	tick     atomic.Int64
	ticking  atomic.Bool
	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
	changes  blockChangeJournal
	// Section occupancy for point queries of stored cave or void air.
	airSections     atomic.Pointer[sync.Map]
	sensors         atomic.Pointer[sensorCache]
	flatSensorFree  bool
	sensorOverrides atomic.Bool
	revisions       atomic.Pointer[columnRevisions]
	// changeHook, when set, sees every accepted block mutation's position.
	changeHook atomic.Pointer[func(Pos)]
	// blockEntities holds the block entity compounds the last load read
	// out of the region files - a chest's contents, a sign's text -
	// which the server turns back into its own stores. The world owns
	// only the blocks; this is the pass-through for everything the
	// blocks do not say.
	blockEntities []map[string]any
	// Native pending records stay separate from terrain until the server restores
	// its queues. Duplicate entries and their list order are significant.
	savedChunkTicks  map[[2]int32]SavedChunkTicks
	referencedStarts map[chunkKey]*referencedChunk
	// Saved flat columns keep only the cells that differ from the generator.
	// The server takes ownership when it restores the dimension.
	savedFlatBiomes map[[3]int]string
	// base, when set, supplies terrain chunk by chunk (NewProvided).
	base *baseCache
}

// BlockEntities returns the block entities read by the last load, in
// the order the region files held them. Reading again replaces them, so
// a caller that loads twice never sees the same chest twice.
func (w *World) BlockEntities() []map[string]any { return w.blockEntities }

// SetBiome pins the single biome written into region-file palettes.
// mc-go chunks are single-biome until the noise generator lands.
func (w *World) SetBiome(name string) { w.biome = name }

// Biome is the dimension's single biome name (the flat world palette).
func (w *World) Biome() string { return w.biomeName() }

// New builds a sharded world with live workers generating the vanilla
// flat preset. shards<=0 defaults to 8.
func New(bus *event.Bus, shards int) *World {
	w := newGenWorld(bus, shards, flat, nil)
	w.flatSensorFree = true
	return w
}

// NewGen is New with a caller-supplied terrain generator. The generator is
// pure and must be safe to call from concurrent readers.
func NewGen(bus *event.Bus, shards int, gen func(Pos) Block) *World {
	if shards <= 0 {
		shards = 8
	}
	sensorFree := gen == nil
	if gen == nil {
		gen = flat
	}
	w := newGenWorld(bus, shards, gen, nil)
	w.flatSensorFree = sensorFree
	return w
}

func newGenWorld(bus *event.Bus, shards int, gen func(Pos) Block, base *baseCache) *World {
	if shards <= 0 {
		shards = 8
	}
	w := &World{bus: bus, gen: gen, base: base, stop: make(chan struct{})}
	for i := 0; i < shards; i++ {
		s := newShard(gen, base)
		w.shards = append(w.shards, s)
		s.start()
	}
	return w
}

// Start launches the tick loop (no-op if already ticking).
func (w *World) Start() {
	if !w.ticking.CompareAndSwap(false, true) {
		return
	}
	w.wg.Add(1)
	go w.tickLoop()
}

// Stop halts ticks and shard workers. Safe to call from multiple
// goroutines: the close runs once and every caller waits out the
// workers.
func (w *World) Stop() {
	w.stopOnce.Do(func() { close(w.stop) })
	for _, s := range w.shards {
		s.stop()
	}
	w.wg.Wait()
}

// TickCount is the number of completed ticks.
func (w *World) TickCount() int64 { return w.tick.Load() }

// ShardCount exposes sizing for tests/metrics.
func (w *World) ShardCount() int { return len(w.shards) }

func (w *World) tickLoop() {
	defer w.wg.Done()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
			n := w.tick.Add(1)
			var wg sync.WaitGroup
			for _, s := range w.shards {
				wg.Add(1)
				go func(s *shard) {
					defer wg.Done()
					s.onTick(n)
				}(s)
			}
			wg.Wait()
			if w.bus != nil {
				w.bus.Publish(event.TopicTick, n)
			}
		}
	}
}

// shardFor routes a column to its owner shard.
//
// The mix is deliberately arithmetic rather than hash.Hash: this is on
// the path of every block read, and a chunk's worth of reads is nearly a
// hundred thousand calls - allocating an fnv digest for each of them cost
// more than everything else a chunk packet does put together (see
// FillBox, which now hashes once per column rather than once per block).
func (w *World) shardFor(x, z int) *shard {
	h := uint32(x)*0x9E3779B1 ^ uint32(z)*0x85EBCA77
	h ^= h >> 15
	h *= 0xC2B2AE35
	h ^= h >> 13
	return w.shards[h%uint32(len(w.shards))]
}

// GetBlock reads the visible state at a position.
func (w *World) GetBlock(p Pos) Block {
	block := w.shardFor(p.X, p.Z).get(p)
	if (block == caveAirBlock || block == voidAirBlock) && !w.SectionHasNonAir(p) {
		return Air
	}
	return block
}

// ReadColumn fills dst from bottom upward, including raw cave and void
// air like FillBox. All cells in this vertical line live on one shard.
// Use its point-read lock directly so frequent height scans do not need
// to group requests, launch workers or copy from a response buffer.
func (w *World) ReadColumn(bottom Pos, dst []Block) {
	if len(dst) == 0 {
		return
	}
	s := w.shardFor(bottom.X, bottom.Z)
	var base *BaseChunk
	if s.base != nil {
		base = s.base.chunk(bottom.X>>4, bottom.Z>>4)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range dst {
		p := Pos{X: bottom.X, Y: bottom.Y + i, Z: bottom.Z}
		if len(s.data) != 0 {
			if b, ok := s.data[p]; ok {
				dst[i] = b
				continue
			}
		}
		if base != nil {
			dst[i] = base.At(p.X&15, p.Y, p.Z&15)
		} else {
			dst[i] = s.gen(p)
		}
	}
}

// SetBlock stores an override on the owning shard before notifying hooks.
func (w *World) SetBlock(p Pos, b Block) {
	if sensorState(b) {
		w.sensorOverrides.Store(true)
	}
	tracked := false
	if sections := w.airSections.Load(); sections != nil {
		_, tracked = sections.Load(sectionOrigin(p))
	}
	occupancyChanged := w.shardFor(p.X, p.Z).set(p, b, tracked)
	w.invalidateBlock(p, occupancyChanged, &b)
}

// TopMotionBlocking returns the highest motion-blocking cell's Y in
// the column within [minY, maxY] — the value vanilla keeps in its
// MOTION_BLOCKING heightmap, minus one; minY-1 for an all-air column.
func (w *World) TopMotionBlocking(x, z, minY, maxY int) int {
	sh := w.shardFor(x, z)
	resp := make(chan int, 1)
	select {
	case sh.ops <- shardOp{pos: Pos{X: x, Z: z}, topMinY: minY, topMaxY: maxY, topResp: resp}:
		return <-resp
	case <-sh.done:
		return sh.topAt(x, z, minY, maxY)
	}
}

// Spawn returns the flat-world spawn point, matching vanilla's for a
// default flat world: block (0,-60,0), which the real 26.2 server
// writes into level.dat's spawn.pos, centered on the origin column.
func (w *World) Spawn() (x, y, z float64) { return 0.5, -60, 0.5 }

// FillBox reads every block in the inclusive box [min, max] into out,
// ordered x-fastest: index = ((y-min.Y)*dz + (z-min.Z))*dx + (x-min.X).
// Positions are grouped by owning shard so a box costs one round trip
// per shard instead of one per block.
//
// The grouping is by column: every block of one (x, z) belongs to the
// same shard, so the owning shard is looked up once per column rather
// than once per block, and the shard is handed the columns it owns
// rather than a position for every block. A chunk column is nearly a
// hundred thousand blocks, so the difference is most of what the packet
// costs to build.
func (w *World) FillBox(min, max Pos, out []Block) {
	w.fillBox(min, max, out, false)
}

func (w *World) fillBox(min, max Pos, out []Block, useStoppedOverrides bool) {
	dx := max.X - min.X + 1
	dy := max.Y - min.Y + 1
	dz := max.Z - min.Z + 1
	byShard := make(map[*shard][]colRef)
	for z := 0; z < dz; z++ {
		for x := 0; x < dx; x++ {
			s := w.shardFor(min.X+x, min.Z+z)
			byShard[s] = append(byShard[s], colRef{x: x, z: z})
		}
	}
	type res struct {
		cols   []colRef
		got    []Block
		source *shard
	}
	ch := make(chan res, len(byShard))
	for s, cols := range byShard {
		go func(s *shard, cols []colRef) {
			resp := make(chan []Block, 1)
			select {
			case s.ops <- shardOp{
				cols: cols, boxX: min.X, boxY: min.Y, boxZ: min.Z,
				colDY: dy, colsResp: resp,
			}:
				ch <- res{cols: cols, got: <-resp, source: s}
			case <-s.done:
				get := w.gen
				if useStoppedOverrides {
					get = s.get
				}
				got := make([]Block, len(cols)*dy)
				for i, c := range cols {
					for y := 0; y < dy; y++ {
						got[i*dy+y] = get(Pos{min.X + c.x, min.Y + y, min.Z + c.z})
					}
				}
				ch <- res{cols: cols, got: got}
			}
		}(s, cols)
	}
	// A column's blocks are one layer apart in out: each is dy slots
	// from the next, and a layer is dx slots wide.
	// Most of a chunk is air, so clear out once and store only the rest.
	stride := dx * dz
	clear(out[:stride*dy])
	for range byShard {
		r := <-ch
		for i, c := range r.cols {
			base := c.z*dx + c.x
			for y, b := range r.got[i*dy:][:dy] {
				if b != Air {
					out[base+y*stride] = b
				}
			}
		}
		if r.source != nil {
			r.source.returnColumnBuffer(r.got)
		}
	}
}

// colRef is one column of a FillBox, as offsets from the box's minimum.
type colRef struct{ x, z int }

// flat returns the vanilla default flat preset value: bedrock at the
// world floor, two dirt layers, then grass; air above. Pure function,
// no locking.
func flat(p Pos) Block {
	switch p.Y {
	case -64:
		if b, ok := BlockState("bedrock"); ok {
			return b
		}
		return Stone
	case -63, -62:
		return Dirt
	case -61:
		return Grass
	default:
		return Air
	}
}

// BlockStateMust returns the default state id for a known block name,
// panicking on unknown names. Generated tables are exact, so a missing
// block here is a programming error.
func BlockStateMust(name string) Block {
	if b, ok := blockStates[name]; ok {
		return b
	}
	panic("world: unknown block state " + name)
}
