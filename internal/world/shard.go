package world

import (
	"sync"
	"sync/atomic"
)

// maxColumnBufferBlocks limits the idle response buffer to 256 KiB per shard.
const maxColumnBufferBlocks = 64 * 1024

// shard stores block overrides for its columns. Point reads and writes use
// the local lock. The worker still serves bulk, height and snapshot requests.
type shard struct {
	mu   sync.RWMutex // protects data and tops
	data map[Pos]Block
	// edited holds the columns with an override, so a bulk read checks an
	// untouched column once instead of looking up each of its blocks.
	edited map[[2]int]struct{}
	gen    func(Pos) Block
	base   *baseCache
	// tops caches each column's highest motion-blocking Y — the live
	// MOTION_BLOCKING heightmap, populated on first query and dropped
	// when a write lands at or above it.
	tops     map[[2]int]int
	ops      chan shardOp
	stopCh   chan struct{}
	done     chan struct{}
	stopOnce sync.Once
	tick     atomic.Int64

	columnBufferMu sync.Mutex
	columnBuffer   []Block // spare, available after the FillBox caller copies it
}

type shardOp struct {
	// Bulk read: whole columns of a FillBox box in, their blocks out,
	// colDY per column, columns in the order they were asked for.
	cols       []colRef
	boxX       int
	boxY       int
	boxZ       int
	colDY      int
	colsResp   chan []Block
	positions  []Pos
	blocksResp chan []Block
	// Snapshot: copy of the override map out.
	snapResp chan map[Pos]Block
	// Column-top query: highest motion-blocking Y in column (pos.X,
	// pos.Z) within [topMinY, topMaxY], or topMinY-1 for all air.
	pos     Pos
	topMinY int
	topMaxY int
	topResp chan int
}

func newShard(gen func(Pos) Block, base *baseCache) *shard {
	return &shard{
		data:   make(map[Pos]Block),
		edited: make(map[[2]int]struct{}),
		gen:    gen,
		base:   base,
		ops:    make(chan shardOp),
		stopCh: make(chan struct{}),
		done:   make(chan struct{}),
	}
}

func (s *shard) start() {
	go func() {
		defer close(s.done)
		for {
			select {
			case <-s.stopCh:
				return
			case op := <-s.ops:
				if op.topResp != nil {
					op.topResp <- s.topAt(op.pos.X, op.pos.Z, op.topMinY, op.topMaxY)
				} else if op.snapResp != nil {
					op.snapResp <- s.copyOverrides()
				} else if op.blocksResp != nil {
					out := make([]Block, len(op.positions))
					s.mu.RLock()
					for i, pos := range op.positions {
						b, ok := s.data[pos]
						if !ok {
							b = s.gen(pos)
						}
						out[i] = b
					}
					s.mu.RUnlock()
					op.blocksResp <- out
				} else if op.colsResp != nil {
					op.colsResp <- s.readColumns(op)
				}
			}
		}
	}()
}

// readColumns keeps the last base chunk for the duration of one bulk read.
func (s *shard) readColumns(op shardOp) []Block {
	out := s.takeColumnBuffer(len(op.cols) * op.colDY)
	s.mu.RLock()
	defer s.mu.RUnlock()
	gen := s.gen
	var key [2]int
	var chunk *BaseChunk
	baseAt := func(x, z int) *BaseChunk {
		next := [2]int{x >> 4, z >> 4}
		if chunk == nil || key != next {
			key, chunk = next, s.base.chunk(next[0], next[1])
		}
		return chunk
	}
	if s.base != nil {
		gen = func(p Pos) Block { return baseAt(p.X, p.Z).At(p.X&15, p.Y, p.Z&15) }
	}
	for i, c := range op.cols {
		x, z := op.boxX+c.x, op.boxZ+c.z
		if _, edited := s.edited[[2]int{x, z}]; !edited {
			column := out[i*op.colDY:][:op.colDY]
			if s.base != nil {
				baseAt(x, z).readColumn(x&15, op.boxY, z&15, column)
				continue
			}
			for y := range column {
				column[y] = gen(Pos{x, op.boxY + y, z})
			}
			continue
		}
		for y := 0; y < op.colDY; y++ {
			p := Pos{x, op.boxY + y, z}
			b, ok := s.data[p]
			if !ok {
				b = gen(p)
			}
			out[i*op.colDY+y] = b
		}
	}
	return out
}

// takeColumnBuffer lends one response buffer exclusively to a bulk request.
func (s *shard) takeColumnBuffer(size int) []Block {
	if size > 0 && size <= maxColumnBufferBlocks {
		s.columnBufferMu.Lock()
		buffer := s.columnBuffer
		if cap(buffer) >= size {
			s.columnBuffer = nil
			s.columnBufferMu.Unlock()
			return buffer[:size]
		}
		s.columnBufferMu.Unlock()
	}
	return make([]Block, size)
}

func (s *shard) returnColumnBuffer(buffer []Block) {
	if cap(buffer) == 0 || cap(buffer) > maxColumnBufferBlocks {
		return
	}
	s.columnBufferMu.Lock()
	defer s.columnBufferMu.Unlock()
	select {
	case <-s.done:
		return
	default:
	}
	if cap(buffer) > cap(s.columnBuffer) {
		s.columnBuffer = buffer[:0]
	}
}

// topAt scans the column top-down once and caches the highest
// motion-blocking cell's Y; later writes at or above it invalidate.
// minY-1 reports a column with nothing blocking at all.
func (s *shard) topAt(x, z, minY, maxY int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tops == nil {
		s.tops = make(map[[2]int]int)
	}
	key := [2]int{x, z}
	if t, ok := s.tops[key]; ok {
		return t
	}
	for y := maxY; y >= minY; y-- {
		p := Pos{x, y, z}
		b, ok := s.data[p]
		if !ok {
			b = s.gen(p)
		}
		if motionBlockingBlock(b) {
			s.tops[key] = y
			return y
		}
	}
	s.tops[key] = minY - 1
	return minY - 1
}

// motionBlockingBlock is the MOTION_BLOCKING heightmap predicate: a
// collision shape or a fluid. Full snow collides; thinner layers do
// not. Waterlogged non-solids carry a fluid either way.
func motionBlockingBlock(b Block) bool {
	if b == Air {
		return false
	}
	name, ok := StateOwner(b)
	if !ok {
		return false
	}
	if !NonSolid(b) {
		return true
	}
	if isFluid(name) {
		return true
	}
	if name == "snow" {
		if l, _ := StateProperty(b, "layers"); l == "8" {
			return true
		}
	}
	if wl, _ := StateProperty(b, "waterlogged"); wl == "true" {
		return true
	}
	return false
}

// stop joins the worker and drains active point reads once. Callers can
// still access the stopped shard's storage under the same lock.
func (s *shard) stop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		<-s.done
		s.columnBufferMu.Lock()
		s.columnBuffer = nil
		s.columnBufferMu.Unlock()
		s.mu.Lock()
		s.mu.Unlock()
	})
}

func (s *shard) get(p Pos) Block {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if b, ok := s.data[p]; ok {
		return b
	}
	return s.gen(p)
}

func (s *shard) set(p Pos, b Block, checkOccupancy bool) bool {
	return s.updateOverride(p, b, false, checkOccupancy)
}

func (s *shard) delete(p Pos) {
	s.updateOverride(p, Air, true, false)
}

func (s *shard) updateOverride(p Pos, b Block, remove, checkOccupancy bool) (occupancyMayChange bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A lookup can start during any write. With no cache entry at the
	// start, allow invalidation without reading the previous block.
	occupancyMayChange = true
	if checkOccupancy {
		old, ok := s.data[p]
		if !ok {
			old = s.gen(p)
		}
		occupancyMayChange = IsAir(old) != IsAir(b)
	}
	if remove {
		delete(s.data, p)
	} else {
		s.data[p] = b
		s.edited[[2]int{p.X, p.Z}] = struct{}{}
	}
	select {
	case <-s.done:
		// Preserve the existing stopped world's override-only writes.
		return occupancyMayChange
	default:
	}
	key := [2]int{p.X, p.Z}
	top, ok := s.tops[key]
	if !ok {
		return occupancyMayChange
	}
	switch {
	case remove && p.Y >= top:
		delete(s.tops, key)
	case p.Y > top && motionBlockingBlock(b):
		s.tops[key] = p.Y
	case p.Y == top && !motionBlockingBlock(b):
		delete(s.tops, key)
	}
	return occupancyMayChange
}

// snapshot returns a copy of the override map via rendezvous.
func (s *shard) snapshot() map[Pos]Block {
	resp := make(chan map[Pos]Block, 1)
	select {
	case s.ops <- shardOp{snapResp: resp}:
		return <-resp
	case <-s.done:
		return s.copyOverrides()
	}
}

func (s *shard) copyOverrides() map[Pos]Block {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[Pos]Block, len(s.data))
	for p, b := range s.data {
		cp[p] = b
	}
	return cp
}

func (s *shard) onTick(n int64) { s.tick.Store(n) }
