package server

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"runtime"
	"sync"

	"mc-go/internal/world"
	"mc-go/internal/worldgen"
)

// Level types the overworld can be generated with.
const (
	LevelTypeFlat        = "flat"
	LevelTypeNormal      = "normal"
	LevelTypeAmplified   = "amplified"
	LevelTypeLargeBiomes = "large_biomes"
)

// terrainSource feeds a provided world from the noise generator.
//
// Vanilla decorates a chunk (FEATURES) only once its neighbours have
// their terrain, its features may write one chunk into each neighbour,
// and a chunk is lit and finished only after all eight neighbours were
// decorated — so nothing writes into a finished chunk. The source keeps
// the same invariant: a requested chunk is handed to the world once the
// 3x3 around it is decorated, and proto chunks are dropped when no
// pending decoration can still read them.
//
// Terrain is a pure function of the seed, so it is generated in
// parallel. Decoration writes across chunk borders and runs one chunk
// at a time.
type terrainSource struct {
	g *worldgen.Generator
	// Explorer targets selected by the simulation owner for this level.
	mapTargets      map[worldgen.StructureLocation]bool
	workers         int
	prefetchRadius  int32
	detachJoinFacts bool
	// onGenerated sees every chunk the first time it is handed out —
	// the SPAWN status, where chunk-generation mobs are placed. The
	// biome is the zoomed one at (minX, maxY, minZ).
	onGenerated func(cx, cz int, biome string)
	maxY        int32

	tmu    sync.Mutex
	terr   map[[2]int32]*terrainEntry
	pruned map[[2]int32]bool

	dmu      sync.Mutex
	deco     map[[2]int32]bool
	provided map[[2]int32]bool

	// fresh lists handed-out chunks whose post-processing has not run.
	freshMu sync.Mutex
	fresh   [][2]int
	// genEntities are the feature/structure entities (crystals and residents)
	// of chunks handed out since the last drain (drainGenEntities).
	genEntities  []worldgen.GenEntity
	genLeafTicks []worldgen.GeneratedLeafTick
}

type terrainEntry struct {
	once sync.Once
	p    *worldgen.ProtoChunk
}

// newTerrainSource builds a source for one dimension: its noise
// settings, biome source ("the_end" for the end's) and level bounds.
func newTerrainSource(seed int64, overlay map[string]json.RawMessage, settings, biomes string, minY, height int, structures bool) (*terrainSource, error) {
	data := worldgen.Vanilla()
	if len(overlay) != 0 {
		data = worldgen.Overlay(data, overlay)
	}
	g, err := worldgen.NewGenerator(data, settings, biomes, seed)
	if err != nil {
		return nil, err
	}
	g.RS.SetLevelBounds(int32(minY), int32(height))
	g.Structures = structures
	prefetchRadius := int32(3)
	detachJoinFacts := settings == "overworld" && biomes == "overworld" && !structures && len(overlay) == 0
	if detachJoinFacts {
		// Each of the nine decoration centers needs its own 3x3 of
		// terrain. Their union is the 5x5 around the requested chunk.
		prefetchRadius = 2
	}
	return &terrainSource{
		g: g, workers: max(1, runtime.NumCPU()), prefetchRadius: prefetchRadius,
		detachJoinFacts: detachJoinFacts, maxY: int32(minY + height - 1),
		terr: map[[2]int32]*terrainEntry{}, pruned: map[[2]int32]bool{}, deco: map[[2]int32]bool{}, provided: map[[2]int32]bool{},
	}, nil
}

// terrain returns k's terrain-stage proto chunk, generating it once.
func (t *terrainSource) terrain(k [2]int32) *worldgen.ProtoChunk {
	t.tmu.Lock()
	e := t.terr[k]
	if e == nil {
		e = &terrainEntry{}
		t.terr[k] = e
	}
	t.tmu.Unlock()
	e.once.Do(func() { e.p = t.g.Terrain(k[0], k[1]) })
	return e.p
}

// prefetch generates the terrain of keys on the worker pool.
func (t *terrainSource) prefetch(keys [][2]int32) {
	var todo [][2]int32
	t.tmu.Lock()
	for _, k := range keys {
		if t.terr[k] == nil && !t.pruned[k] {
			todo = append(todo, k)
		}
	}
	t.tmu.Unlock()
	if len(todo) == 0 {
		return
	}
	var wg sync.WaitGroup
	next := make(chan [2]int32)
	for i := 0; i < min(t.workers, len(todo)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range next {
				t.terrain(k)
			}
		}()
	}
	for _, k := range todo {
		next <- k
	}
	close(next)
	wg.Wait()
}

func around(cx, cz, r int32) [][2]int32 {
	var out [][2]int32
	for dz := -r; dz <= r; dz++ {
		for dx := -r; dx <= r; dx++ {
			out = append(out, [2]int32{cx + dx, cz + dz})
		}
	}
	return out
}

// ProvideChunk is world.ChunkProvider: decorate the 3x3 around the
// chunk (each needing its own 3x3 of terrain) and return it finished.
func (t *terrainSource) ProvideChunk(x, z int) *world.BaseChunk {
	cx, cz := int32(x), int32(z)
	t.prefetch(around(cx, cz, t.prefetchRadius))
	t.dmu.Lock()
	defer t.dmu.Unlock()
	for _, k := range around(cx, cz, 1) {
		if t.deco[k] {
			continue
		}
		near := map[[2]int32]*worldgen.ProtoChunk{}
		for _, n := range around(k[0], k[1], 1) {
			near[n] = t.terrain(n)
		}
		t.g.Decorate(t.g.NewRegion(near[k], near))
		t.deco[k] = true
	}
	p := t.terrain([2]int32{cx, cz})
	worldgen.PostProcessBubbleColumns(p)
	if t.g.Structures {
		// Structure fences and bars connect to their neighbours.
		near := map[[2]int32]*worldgen.ProtoChunk{}
		for _, n := range around(cx, cz, 1) {
			near[n] = t.terrain(n)
		}
		worldgen.PostProcessShapes(p, near)
	}
	base := protoToBase(p)
	if t.g.Structures {
		base.Structures = t.g.StructuresTag(cx, cz)
	}
	if !t.provided[[2]int32{cx, cz}] && t.onGenerated != nil {
		t.onGenerated(x, z, t.g.BiomeAt(cx*16, t.maxY, cz*16))
	}
	firstProvided := !t.provided[[2]int32{cx, cz}]
	t.provided[[2]int32{cx, cz}] = true
	if len(base.PostProcess) > 0 || len(base.BlockEntities) > 0 || len(p.Entities) > 0 || (firstProvided && len(p.LeafTicks) > 0) {
		t.freshMu.Lock()
		if len(base.PostProcess) > 0 || len(base.BlockEntities) > 0 {
			t.fresh = append(t.fresh, [2]int{x, z})
		}
		t.genEntities = append(t.genEntities, p.Entities...)
		if firstProvided {
			t.genLeafTicks = append(t.genLeafTicks, p.LeafTicks...)
		}
		t.freshMu.Unlock()
	}
	t.prune(cx, cz)
	return base
}

// prune drops protos nothing can read any more: one already handed
// out whose whole 5x5 neighbourhood is decorated.
func (t *terrainSource) prune(cx, cz int32) {
	t.tmu.Lock()
	defer t.tmu.Unlock()
	for _, k := range around(cx, cz, 2) {
		if _, ok := t.terr[k]; !ok || !t.provided[k] {
			continue
		}
		done := true
		for _, n := range around(k[0], k[1], 2) {
			if !t.deco[n] {
				done = false
				break
			}
		}
		if done {
			delete(t.terr, k)
			t.pruned[k] = true
			t.g.ForgetChunk(k[0], k[1])
		}
	}
}

func protoToBase(p *worldgen.ProtoChunk) *world.BaseChunk {
	n := int(p.Height) / 16
	b := &world.BaseChunk{MinY: int(p.MinY), Height: int(p.Height), Sections: make([][]world.Block, n), Biomes: make([]string, len(p.Biomes))}
	for s := 0; s < n; s++ {
		sec := p.Blocks[s*4096 : (s+1)*4096]
		empty := true
		for _, v := range sec {
			if v != world.Air {
				empty = false
				break
			}
		}
		if !empty {
			b.Sections[s] = append([]world.Block(nil), sec...)
		}
	}
	for i, name := range p.Biomes {
		b.Biomes[i] = "minecraft:" + name
	}
	for _, m := range p.PostProcessFluids() {
		b.PostProcess = append(b.PostProcess, world.Pos{X: int(m[0]), Y: int(m[1]), Z: int(m[2])})
	}
	for _, be := range p.BlockEntities() {
		b.BlockEntities = append(b.BlockEntities, world.BaseBlockEntity{Pos: world.Pos{X: int(be.Pos[0]), Y: int(be.Pos[1]), Z: int(be.Pos[2])}, Data: be.Data})
	}
	return b
}

// postProcessStep is the fluid half of LevelChunk.postProcessGeneration
// for generated chunks: each marked fluid ticks once, immediately, as
// the chunk enters the ticking world — that is what starts cave
// waterfalls and lava falls. A chunk waits until its eight neighbours
// exist, as a ticking chunk's do; the flow itself then continues
// through the scheduled fluid ticks.
func (s *Server) postProcessStep() {
	for _, d := range s.dims {
		t := d.terrain
		if t == nil {
			continue
		}
		t.freshMu.Lock()
		keys := t.fresh
		t.fresh = nil
		t.freshMu.Unlock()
		var wait [][2]int
		for _, k := range keys {
			// Generated block entities join the level as the chunk
			// does (LevelChunk.postProcessGeneration promotes them).
			s.installGenBlockEntities(d, k[0], k[1])
			ready := true
			for dz := -1; dz <= 1 && ready; dz++ {
				for dx := -1; dx <= 1; dx++ {
					if d.w.PeekBaseChunk(k[0]+dx, k[1]+dz) == nil {
						ready = false
						break
					}
				}
			}
			if !ready {
				wait = append(wait, k)
				continue
			}
			for _, p := range d.w.PeekBaseChunk(k[0], k[1]).PostProcess {
				s.fluidTick(d, p)
			}
		}
		if len(wait) > 0 {
			t.freshMu.Lock()
			t.fresh = append(t.fresh, wait...)
			t.freshMu.Unlock()
		}
	}
}

// applyLevelType rebuilds the overworld for the configured level type
// before anything reads it. Flat stays the default.
func (s *Server) applyLevelType() error {
	if s.LevelType == "" || s.LevelType == LevelTypeFlat {
		if s.FlatPreset != nil {
			s.applyFlatPreset(s.FlatPreset)
		}
		return nil
	}
	settings, ok := map[string]string{
		LevelTypeNormal: "overworld", LevelTypeAmplified: "amplified", LevelTypeLargeBiomes: "large_biomes",
	}[s.LevelType]
	if !ok {
		return fmt.Errorf("unknown level type %q", s.LevelType)
	}
	d := s.dims[dimOverworld]
	src, err := newTerrainSource(s.WorldSeed, s.WorldgenOverlay, settings, "overworld", d.minY, d.height, s.GenerateStructures)
	if err != nil {
		return err
	}
	// The nether and end generate from their own noise settings.
	for _, o := range []struct{ dim, settings, biomes string }{
		{dimNether, "nether", "nether"}, {dimEnd, "end", "the_end"},
	} {
		od := s.dims[o.dim]
		osrc, err := newTerrainSource(s.WorldSeed, s.WorldgenOverlay, o.settings, o.biomes, od.minY, od.height, s.GenerateStructures)
		if err != nil {
			return err
		}
		dimName := o.dim
		osrc.onGenerated = func(cx, cz int, biome string) { s.queueChunkGenSpawn(dimName, cx, cz, biome) }
		od.terrain = osrc
		ow := world.NewProvided(s.bus, 8, osrc)
		ow.SetBiome(od.biome)
		prev := od.w
		od.w = ow
		od.terrain = osrc
		od.flat = false
		od.seaLevel = osrc.g.RS.SeaLevel()
		prev.Stop()
	}
	old := s.world
	src.onGenerated = func(cx, cz int, biome string) { s.queueChunkGenSpawn(dimOverworld, cx, cz, biome) }
	d.terrain = src
	w := world.NewProvided(s.bus, 8, src)
	w.SetBiome("minecraft:plains")
	s.world = w
	d.w = w
	d.terrain = src
	d.flat = false
	d.seaLevel = src.g.RS.SeaLevel()
	d.biome = "minecraft:plains"
	s.terrain = src
	old.Stop()
	s.spawnMu.Lock()
	have := s.haveSpawn
	s.spawnMu.Unlock()
	if !have {
		x, y, z := s.findInitialSpawn(src)
		s.setWorldSpawn(x, y, z)
	}
	return nil
}

// findInitialSpawn is MinecraftServer.setInitialSpawn: the climate
// spawn finder's chunk, then an 11x11 chunk spiral for the first column
// whose surface is solid ground (PlayerSpawnFinder.getSpawnPosInChunk).
func (s *Server) findInitialSpawn(src *terrainSource) (int, int, int) {
	sx, sz := src.g.RS.FindSpawnPosition()
	cx, cz := int(sx)>>4, int(sz)>>4
	spawnX, spawnY, spawnZ := cx*16+8, 64, cz*16+8
	x, z, dx, dz := 0, 0, 0, -1
	for i := 0; i < 11*11; i++ {
		if x >= -5 && x <= 5 && z >= -5 && z <= 5 {
			if px, py, pz, ok := s.spawnPosInChunk(cx+x, cz+z); ok {
				return px, py, pz
			}
		}
		if x == z || (x < 0 && x == -z) || (x > 0 && x == 1-z) {
			dx, dz = -dz, dx
		}
		x += dx
		z += dz
	}
	return spawnX, spawnY, spawnZ
}

func (s *Server) spawnPosInChunk(cx, cz int) (int, int, int, bool) {
	d := s.dims[dimOverworld]
	col := make([]world.Block, d.height)
	for lx := 0; lx < 16; lx++ {
		for lz := 0; lz < 16; lz++ {
			if y, ok := d.levelRespawnY(cx*16+lx, cz*16+lz, col); ok {
				return cx*16 + lx, y, cz*16 + lz, true
			}
		}
	}
	return 0, 0, 0, false
}

// levelRespawnY finds the spawn height for a column of the Overworld.
// It returns the cell above the first full-topped block
// at or below the motion-blocking top, unless a fluid comes first or
// the surface is a non-blocking cover over the ocean floor.
func (d *dimension) levelRespawnY(x, z int, col []world.Block) (int, bool) {
	d.w.FillBox(world.Pos{X: x, Y: d.minY, Z: z}, world.Pos{X: x, Y: d.minY + d.height - 1, Z: z}, col)
	top := func(pred func(world.Block) bool) int {
		for i := len(col) - 1; i >= 0; i-- {
			if pred(col[i]) {
				return i
			}
		}
		return -1
	}
	mb := top(worldgen.MotionBlocking)
	if mb < 0 {
		return 0, false
	}
	ws := top(func(b world.Block) bool { return !worldgen.IsAir(b) })
	if ws <= mb && ws > top(worldgen.BlocksMotion) {
		return 0, false
	}
	for i := min(mb+1, len(col)-1); i >= 0; i-- {
		b := col[i]
		if worldgen.HasFluid(b) {
			return 0, false
		}
		if worldgen.SturdyUp(b) {
			return d.minY + i + 1, true
		}
	}
	return 0, false
}

func (s *Server) playerSpawn(d *dimension) (float64, float64, float64) {
	return s.playerSpawnAt(d, s.rawDefaultSpawn().pos)
}

// playerSpawnAt examines up to 1,024 Overworld candidates from a random
// offset. Adventure, an exhausted search and the current fallback for other
// dimensions resolve height in the suggested column.
func (s *Server) playerSpawnAt(d *dimension, pos [3]int) (float64, float64, float64) {
	sx, sy, sz := pos[0], pos[1], pos[2]
	if d.name == dimOverworld && s.GameMode != GameModeAdventure {
		r := s.spawnSearchRadius(d, sx, sz)
		side := 2*r + 1
		count := int(min(1024, int64(side)*int64(side)))
		stride := 17
		if count <= 16 {
			stride = count - 1
		}
		off := rand.Intn(count)
		col := make([]world.Block, d.height)
		for i := 0; i < count; i++ {
			idx := (off + stride*i) % count
			cx, cz := sx+idx%side-r, sz+idx/side-r
			if py, ok := d.levelRespawnY(cx, cz, col); ok && d.spawnBoxFree(cx, py, cz) {
				return float64(cx) + 0.5, float64(py), float64(cz) + 0.5
			}
		}
	}
	return d.fixupSpawnHeight(sx, sy, sz)
}

func (s *Server) spawnSearchRadius(d *dimension, x, z int) int {
	minX, maxX, minZ, maxZ := s.borderFor(d.name).bounds()
	distance := int(math.Floor(min(float64(x)-minX, maxX-float64(x), float64(z)-minZ, maxZ-float64(z))))
	if distance <= 1 {
		return 1
	}
	return min(max(0, s.gameRuleInt("minecraft:respawn_radius")), distance)
}

// spawnBoxFree approximates noCollisionNoLiquid for the player's box
// standing at (x, y, z): its two cells neither block motion nor hold
// fluid.
func (d *dimension) spawnBoxFree(x, y, z int) bool {
	for dy := 0; dy < 2; dy++ {
		b := d.w.GetBlock(world.Pos{X: x, Y: y + dy, Z: z})
		if worldgen.BlocksMotion(b) || worldgen.HasFluid(b) {
			return false
		}
	}
	return true
}

// fixupSpawnHeight is PlayerSpawnFinder.fixupSpawnHeight: rise out of
// anything solid, then drop through free cells to the ground.
func (d *dimension) fixupSpawnHeight(x, y, z int) (float64, float64, float64) {
	maxY, minY := d.minY+d.height-1, d.minY
	for !d.spawnBoxFree(x, y, z) && y < maxY {
		y++
	}
	y--
	for d.spawnBoxFree(x, y, z) && y > minY {
		y--
	}
	y++
	return float64(x) + 0.5, float64(y), float64(z) + 0.5
}

// applyFlatPreset swaps the flat overworld for a custom preset's layers
// and biome; a world without a saved spawn spawns on top of the layers
// at the origin column, as the real server's flat spawn search finds.
func (s *Server) applyFlatPreset(p *world.FlatPreset) {
	d := s.dims[dimOverworld]
	gen, top := world.FlatGen(p, d.minY)
	old := s.world
	w := world.NewGen(s.bus, 8, gen)
	w.SetBiome(p.Biome)
	s.world = w
	d.w = w
	d.biome = p.Biome
	d.flatTop = top
	old.Stop()
	s.spawnMu.Lock()
	have := s.haveSpawn
	s.spawnMu.Unlock()
	if !have {
		s.setWorldSpawn(0, top, 0)
	}
}

// drainGeneratedLeafTicksOwned transfers detached worker output to the
// simulation-owned scheduler; a generated chunk may remain dormant at FULL.
func (s *Server) drainGeneratedLeafTicksOwned() {
	if s.ticks == nil {
		return
	}
	for dim, d := range s.dims {
		if d == nil || d.terrain == nil {
			continue
		}
		t := d.terrain
		t.freshMu.Lock()
		rows := t.genLeafTicks
		t.genLeafTicks = nil
		t.freshMu.Unlock()
		for _, row := range rows {
			p := row.Pos
			s.ticks.deferGeneratedTick(schedKey{dim: dim, pos: world.Pos{X: int(p[0]), Y: int(p[1]), Z: int(p[2])}, kind: tickBlock, block: row.Block}, 0)
		}
	}
}
