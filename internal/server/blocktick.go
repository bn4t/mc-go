package server

import (
	"strings"
	"sync"
	"sync/atomic"

	"mc-go/internal/world"
)

// Random block ticks and scheduled block ticks.
//
// Vanilla gives every loaded chunk a number of random-tick attempts per
// tick (the randomTickSpeed game rule, 3 by default) per 16-block
// section, and each attempt asks the block it lands on to "random
// tick": grass spreads, crops grow, leaves decay, ice and snow form and
// melt. That is what makes an untouched world change over time.
//
// mc-go reproduces the mechanism and the per-block rules. The draws are
// NOT bit-identical to vanilla's: vanilla's sequence depends on its own
// RNG state, which no clean-room implementation can reproduce. What is
// reproduced is the rate (attempts per section per tick) and every rule
// those attempts feed, so statistically and behaviorally the world
// evolves the same way and deterministically reaches the same states
// for the rules that converge.

// randState is a splitmix64 generator. It is used where a draw is
// needed but matching vanilla's exact sequence is not required, and it
// is seeded explicitly so a test can replay a run.
type randState struct {
	seed atomic.Uint64
}

func newRandState(seed uint64) *randState {
	r := &randState{}
	r.seed.Store(seed)
	return r
}

func (r *randState) next() uint64 {
	// The increment reserves one value from the shared stream. The mix
	// only uses that value, so other callers can reserve their draws.
	z := r.seed.Add(0x9E3779B97F4A7C15)
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return z ^ (z >> 31)
}

// intn returns a uniform value in [0, n).
func (r *randState) intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(r.next() % uint64(n))
}

// skip advances the stream by n unused draws, preserving exact RNG state.
func (r *randState) skip(n uint64) {
	r.seed.Add(n * 0x9E3779B97F4A7C15)
}

// nextFloat samples the 24 bits used by a float-valued probability.
func (r *randState) nextFloat() float32 {
	return float32(r.next()>>40) * (1.0 / (1 << 24))
}

// nextDouble returns a uniform value in [0, 1) — Java's 53-bit
// RandomSource.nextDouble.
func (r *randState) nextDouble() float64 {
	return float64(r.next()>>11) * (1.0 / 9007199254740992.0)
}

// chance reports a 1-in-n draw.
func (r *randState) chance(n int) bool {
	if n <= 1 {
		return true
	}
	return r.next()%uint64(n) == 0
}

// randSectionKey identifies one 16^3 section of one dimension.
type randSectionKey struct {
	dim     string
	x, y, z int
}

type randColumnKey struct {
	dim  string
	x, z int
}

func (key randSectionKey) column() randColumnKey {
	return randColumnKey{dim: key.dim, x: key.x, z: key.z}
}

// Section cache flag bits.
const (
	secTickable uint8 = 1 << iota // holds a block with a random-tick rule
	secOpaque                     // holds a block that is neither air nor light-passable
)

// A warm empty section has this bit set. Zero marks a cold entry.
const secFlagsKnown uint8 = 1 << 7

// randColumnLocked requires randMu. A dimension's height stays fixed during
// dispatch. Invalidation clears entries in place, so the dispatcher can keep
// the column and reread it under the lock after each rule runs.
func (s *Server) randColumnLocked(d *dimension, key randColumnKey, create bool) sectionRow {
	column := s.randColumns[key]
	if blocks := (d.sections() + 63) / 64; create && s.randColumns != nil && len(column) < blocks {
		grown := make(sectionRow, blocks)
		copy(grown, column)
		column = grown
		s.randColumns[key] = column
	}
	return column
}

func (s *Server) cacheSectionFlags(d *dimension, sec randSectionKey, flags uint8) {
	if sec.y < 0 || sec.y >= d.sections() {
		return
	}
	s.randMu.Lock()
	defer s.randMu.Unlock()
	if column := s.randColumnLocked(d, sec.column(), true); column != nil {
		column.store(sec.y, flags|secFlagsKnown)
	}
}

// sectionFlags returns the cached flags for a section, scanning it once
// on first use. The scan doubles as the cropLit shortcut: a section with
// no opaque blocks can never shade a crop column, so cropLit skips it
// without a single block read.
func (s *Server) sectionFlags(d *dimension, sec randSectionKey) uint8 {
	if flags, warm := s.sectionFlagsWarm(sec); warm {
		return flags
	}

	min := world.Pos{X: sec.x * 16, Y: d.minY + sec.y*16, Z: sec.z * 16}
	max := world.Pos{X: min.X + 15, Y: min.Y + 15, Z: min.Z + 15}
	var buf [16 * 16 * 16]world.Block
	d.w.FillBox(min, max, buf[:])
	flagsTable := sectionFlagsTable()
	var flags uint8
	for _, b := range buf {
		if b == world.Air {
			continue
		}
		if int(b) < len(flagsTable) {
			flags |= flagsTable[b]
			if flags == secTickable|secOpaque {
				break
			}
		}
	}
	s.cacheSectionFlags(d, sec, flags)
	return flags
}

// sectionHasRandomTicks reports whether a section holds any block with a
// random-tick rule, caching the answer.
//
// This is the difference between a live world and a stalled one: without
// it, every tick samples three positions in every one of a chunk's 24
// sections for all 289 chunks a player keeps loaded — twenty thousand
// block reads a tick, nearly all of them air. Vanilla keeps the same
// fact per section (`LevelChunkSection.isRandomlyTicking`); the cache is
// invalidated whenever a block in the section changes.
func (s *Server) sectionHasRandomTicks(d *dimension, sec randSectionKey) bool {
	return s.sectionFlags(d, sec)&secTickable != 0
}

// sectionFlagsWarm reads the cached classification without scanning.
func (s *Server) sectionFlagsWarm(sec randSectionKey) (uint8, bool) {
	s.randMu.Lock()
	defer s.randMu.Unlock()
	column := s.randColumns[sec.column()]
	flags := column.flags(sec.y)
	return flags &^ secFlagsKnown, flags&secFlagsKnown != 0
}

// nextRandomTickSection skips a run containing no work at this step.
// Each returned section is processed after releasing randMu, so any
// mutation it makes can affect the next lookup in the same column.
func (s *Server) nextRandomTickSection(column sectionRow, start, end int, scanCold bool) (section int, warm bool) {
	s.randMu.Lock()
	defer s.randMu.Unlock()
	return nextSectionWithFlag(column, start, end, secTickable, scanCold)
}

// nextOpaqueSection skips known nonopaque sections, returning cold or
// below-world sections for the original on-demand classification.
func (s *Server) nextOpaqueSection(start randSectionKey, end int) (section int, warm bool) {
	if start.y < 0 {
		return start.y, false
	}
	s.randMu.Lock()
	defer s.randMu.Unlock()
	return nextSectionWithFlag(s.randColumns[start.column()], start.y, end, secOpaque, true)
}

// randScanBudget caps how many cold section-flag scans one tick pays
// for. Sixty-four scans ≈ 2ms — the whole fresh-window warmup drains
// over a few seconds of normal ticking instead of one stalled tick.
const randScanBudget = 64

// warmSectionFlags builds the cached random-tick/light flags for every
// section of column (cx, cz) that lacks them. sendWindow calls it under
// simulation ownership so the tick pass finds its targets already warm.
// Cold skylight columns share one detached scan with light preparation;
// later flag invalidation still pays only for the affected sections.
func (s *Server) warmSectionFlags(d *dimension, cx, cz int) {
	if s.randColumns == nil {
		return
	}
	if d.skylight {
		s.prepareColumnFactsOwned(d, cx, cz)
	}
	for sec := 0; sec < d.height/16; sec++ {
		s.sectionFlags(d, randSectionKey{dim: d.name, x: cx, y: sec, z: cz})
	}
}

// invalidateRandomTickSection drops the cached answer for the section a
// block write touched.
func (s *Server) invalidateRandomTickSection(d *dimension, pos world.Pos) {
	if s.randColumns == nil {
		return
	}
	key := randSectionKey{
		dim: d.name,
		x:   floorDiv(pos.X, 16),
		y:   floorDiv(pos.Y-d.minY, 16),
		z:   floorDiv(pos.Z, 16),
	}
	s.randMu.Lock()
	column := s.randColumns[key.column()]
	if key.y >= 0 && key.y < d.sections() && key.y>>6 < len(column) {
		column.store(key.y, 0)
	}
	s.randMu.Unlock()
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// randomTickStep runs one tick of random block ticks across the chunks
// that have players near them, inside the simulation distance.
func (s *Server) randomTickStep() {
	if s.rng == nil || len(randRules()) == 0 {
		// Nothing in the registry has random-tick behavior, so there is
		// nothing to sample for. This is not just an optimization: it is
		// the same short-circuit vanilla gets from a section whose blocks
		// all report isRandomlyTicking() == false.
		return
	}
	speed := s.randomTickSpeed()
	if speed <= 0 {
		for _, d := range s.dims {
			d.randomArea = randomTickArea{}
		}
		return
	}
	radius := s.currentSimulationDistance()
	for _, d := range s.dims {
		d.randomArea.begin(radius)
	}
	overworld := s.dims[dimOverworld]
	s.sessions.Range(func(_, v any) bool {
		q, ok := v.(*Session)
		if !ok || q.state.Load() != StatePlay {
			return true
		}
		d := q.dimension()
		if d == nil || (d != overworld && s.dims[d.name] != d) {
			return true
		}
		x, _, z, _, _, _ := q.Pos()
		cx, cz := chunkCenterAt(x, z)
		d.randomArea.visit([2]int{cx, cz})
		return true
	})
	for _, d := range s.dims {
		d.randomArea.finish()
		if len(d.randomArea.chunks) > 0 {
			s.randomTickDimensionWithTargets(d, speed, d.randomArea.chunks)
		}
	}
}

// Each distinct player center contributes once to every chunk in its
// simulation square. At radius 32 a chunk has at most 65*65 contributing
// centers, irrespective of the number of players in any one column.
// Only the simulation owner reads and mutates this per-dimension union.
type randomTickArea struct {
	radius                  int
	mark                    bool
	seen                    int
	centers                 map[[2]int]bool
	chunks                  map[[2]int]activeTickColumn
	peakCenters, peakChunks int
}

// An active column keeps a reference to its masks, never a copy of
// their values. Dimension geometry stays fixed while the area is live.
// Release this reference when the last contributing center leaves.
type activeTickColumn struct {
	centers uint16
	flags   sectionRow
}

func (a *randomTickArea) begin(radius int) {
	if a.radius != radius {
		*a = randomTickArea{radius: radius}
	}
	a.mark = !a.mark
	a.seen = 0
}

func (a *randomTickArea) visit(center [2]int) {
	if a.centers == nil {
		a.centers = make(map[[2]int]bool)
		a.chunks = make(map[[2]int]activeTickColumn)
	}
	mark, exists := a.centers[center]
	if !exists || mark != a.mark {
		a.centers[center] = a.mark
		a.seen++
		if !exists {
			a.change(center, true)
		}
	}
}

func (a *randomTickArea) change(center [2]int, add bool) {
	for x := center[0] - a.radius; x <= center[0]+a.radius; x++ {
		for z := center[1] - a.radius; z <= center[1]+a.radius; z++ {
			k := [2]int{x, z}
			column := a.chunks[k]
			if add {
				column.centers++
			} else if column.centers <= 1 {
				delete(a.chunks, k)
				continue
			} else {
				column.centers--
			}
			a.chunks[k] = column
		}
	}
}

// Finish the alternating mark pass. Vacated centers are retired only
// after seeing every session, so swapping places does not change the
// union. Release large idle maps after a dispersed group leaves.
func (a *randomTickArea) finish() {
	a.peakChunks = max(a.peakChunks, len(a.chunks))
	a.peakCenters = max(a.peakCenters, len(a.centers))
	if a.seen < len(a.centers) {
		for k, mark := range a.centers {
			if mark != a.mark {
				a.change(k, false)
				delete(a.centers, k)
			}
		}
	}
	if len(a.centers) == 0 {
		*a = randomTickArea{}
		return
	}
	if a.peakChunks > 4096 && len(a.chunks) < a.peakChunks/4 {
		a.chunks = compactTickMap(a.chunks)
		a.peakChunks = len(a.chunks)
	}
	if a.peakCenters > 256 && len(a.centers) < a.peakCenters/4 {
		a.centers = compactTickMap(a.centers)
		a.peakCenters = len(a.centers)
	}
}

func compactTickMap[T bool | activeTickColumn](old map[[2]int]T) map[[2]int]T {
	next := make(map[[2]int]T, len(old))
	for k, v := range old {
		next[k] = v
	}
	return next
}

// The returned map is valid only through the current pass. Each key is
// visited exactly once, including in overlaps. Visibility and delivery
// of the player's view are separate from this simulation radius.
func (s *Server) randomTickTargets(d *dimension) map[[2]int]activeTickColumn {
	a := &d.randomArea
	a.begin(s.currentSimulationDistance())
	s.sessions.Range(func(_, v any) bool {
		q, ok := v.(*Session)
		if !ok || q.state.Load() != StatePlay || q.dimName() != d.name {
			return true
		}
		x, _, z, _, _, _ := q.Pos()
		cx, cz := chunkCenterAt(x, z)
		a.visit([2]int{cx, cz})
		return true
	})
	a.finish()
	return a.chunks
}

func (s *Server) randomTickDimension(d *dimension, speed int) {
	s.randomTickDimensionWithTargets(d, speed, s.randomTickTargets(d))
}

func (s *Server) randomTickDimensionWithTargets(d *dimension, speed int, chunks map[[2]int]activeTickColumn) {
	if len(chunks) == 0 {
		return
	}
	sections := d.height / 16
	scans := randScanBudget
	raining := s.weatherRaining.Load()
	d.biomesMu.RLock()
	noBiomeEdits := len(d.biomes) == 0
	baseBiome := d.biome
	d.biomesMu.RUnlock()
	baseClimate, hasBaseClimate := biomeClimates[baseBiome]
	seaLevel := int(d.seaLevel)
	// adjustedTemp is monotonically non-increasing in Y, so checking the
	// highest possible Y proves whether a uniform dimension can ever freeze
	// (surface <= minY+height-1) or snow (surface+1 <= minY+height).
	dimCanFreeze := hasBaseClimate && baseClimate.precip && adjustedTemp(baseClimate.temp, d.minY+d.height-1, seaLevel) < 0.15
	dimCanSnow := hasBaseClimate && baseClimate.precip && adjustedTemp(baseClimate.temp, d.minY+d.height, seaLevel) < 0.15
	skipPrecip := noBiomeEdits && (!hasBaseClimate || !baseClimate.precip || (!raining && !dimCanFreeze))
	uniformPrecip := noBiomeEdits && !skipPrecip
	maxAcc := 0
	if uniformPrecip && raining && dimCanSnow {
		maxAcc = s.gameRuleInt("minecraft:max_snow_accumulation_height")
	}

	ruleIdx, rules := randRuleTables()
	s.randMu.Lock()
	locked := true
	unlock := func() {
		if locked {
			s.randMu.Unlock()
			locked = false
		}
	}
	relock := func() {
		if !locked {
			s.randMu.Lock()
			locked = true
		}
	}
	defer unlock()

	for ck, active := range chunks {
		cx, cz := ck[0], ck[1]
		// tickChunk's iceandsnow pass: one 1/48 roll per speed unit
		// picks a random column for freeze/snow-accumulate.
		for i := 0; i < speed; i++ {
			if s.rng.intn(48) == 0 {
				if skipPrecip {
					// Preserve exact RNG draws (x, z) of tickPrecipitation.
					s.rng.skip(2)
				} else if uniformPrecip {
					unlock()
					s.tickPrecipitationUniform(d, cx, cz, baseClimate, raining, dimCanFreeze, dimCanSnow, maxAcc)
					relock()
				} else {
					unlock()
					s.tickPrecipitation(d, cx, cz)
					relock()
				}
			}
		}
		column := active.flags
		if len(column)*64 < sections {
			column = s.randColumnLocked(d, randColumnKey{dim: d.name, x: cx, z: cz}, scans > 0)
			if len(column)*64 >= sections {
				active.flags = column
				chunks[ck] = active
			}
		}
		// Keep randMu held across unchanged sections and chunks; release before
		// cold section scans or live rule callbacks so invalidations and light
		// queries remain visible to subsequent section lookups.
		sec, warm := nextSectionWithFlag(column, 0, sections, secTickable, scans > 0)
		for sec < sections {
			if !warm {
				scans--
				key := randSectionKey{dim: d.name, x: cx, y: sec, z: cz}
				unlock()
				flags := s.sectionFlags(d, key)
				relock()
				if flags&secTickable == 0 {
					sec, warm = nextSectionWithFlag(column, sec+1, sections, secTickable, scans > 0)
					continue
				}
			}
			// Each roll is one uniform position inside the section read
			// live, exactly what vanilla's chunkSource.tickChunk does —
			// speed point reads against the world per section per tick.
			// (Snapshotting the whole section just to roll three cells
			// made the tick do ~4096 shard reads per chunk and starved
			// the loop under load.)
			min := world.Pos{X: cx * 16, Y: d.minY + sec*16, Z: cz * 16}
			for i := 0; i < speed; i++ {
				p := world.Pos{
					X: min.X + s.rng.intn(16),
					Y: min.Y + s.rng.intn(16),
					Z: min.Z + s.rng.intn(16),
				}
				blk := d.w.GetBlock(p)
				if blk == world.Air || int(blk) >= len(ruleIdx) {
					continue
				}
				idx := ruleIdx[blk]
				if idx == 0 {
					continue
				}
				unlock()
				rules[idx](s, d, p, blk)
				relock()
			}
			sec, warm = nextSectionWithFlag(column, sec+1, sections, secTickable, scans > 0)
		}
	}
}

// rtBlock reads a block for a random-tick rule against the live world.
func (s *Server) rtBlock(d *dimension, p world.Pos) world.Block {
	return d.w.GetBlock(p)
}

// randomTickBlock applies a block's random-tick rule, if it has one.
// Rules are keyed by block name so a regenerated block table cannot
// silently shift them.
func (s *Server) randomTickBlock(d *dimension, pos world.Pos) {
	blk := d.w.GetBlock(pos)
	if blk == world.Air {
		return
	}
	ruleIdx, rules := randRuleTables()
	if int(blk) < len(ruleIdx) {
		if idx := ruleIdx[blk]; idx != 0 {
			rules[idx](s, d, pos, blk)
		}
	}
}

// randRules maps a block name to its random-tick behavior. Rules
// are added as their milestone lands; an unknown block simply has none,
// which is also true in vanilla for most blocks. The map builds lazily:
// a package-level initializer would form an init cycle through the rule
// closures back into sectionFlags, which reads this same map.
var (
	randRulesOnce       sync.Once
	randRulesMap        map[string]func(*Server, *dimension, world.Pos, world.Block)
	sectionFlagsByState []uint8
	randRuleIdxByState  []uint16
	randRuleFuncs       []func(*Server, *dimension, world.Pos, world.Block)
)

func initRandRules() {
	randRulesOnce.Do(func() {
		randRulesMap = map[string]func(*Server, *dimension, world.Pos, world.Block){
			"wheat":                   cropRule(7),
			"carrots":                 cropRule(7),
			"potatoes":                cropRule(7),
			"beetroots":               cropRule(3),
			"torchflower_crop":        torchflowerRule,
			"melon_stem":              stemRule("melon", "attached_melon_stem", "supports_melon_stem_fruit"),
			"pumpkin_stem":            stemRule("pumpkin", "attached_pumpkin_stem", "supports_pumpkin_stem_fruit"),
			"nether_wart":             wartRule,
			"cocoa":                   cocoaRule,
			"sweet_berry_bush":        berryRule,
			"pitcher_crop":            pitcherRule,
			"farmland":                farmlandRule,
			"grass_block":             turfRule("grass_block", "dirt"),
			"mycelium":                turfRule("mycelium", "dirt"),
			"crimson_nylium":          nyliumRule,
			"warped_nylium":           nyliumRule,
			"sugar_cane":              sugarCaneRule,
			"cactus":                  cactusRule,
			"bamboo":                  bambooStalkRule,
			"bamboo_sapling":          bambooSaplingRule,
			"chorus_flower":           chorusFlowerRule,
			"weeping_vines":           vineHeadRule("weeping_vines", "weeping_vines_plant", -1, false),
			"twisting_vines":          vineHeadRule("twisting_vines", "twisting_vines_plant", 1, false),
			"cave_vines":              vineHeadRule("cave_vines", "cave_vines_plant", -1, true),
			"kelp":                    vineHeadRule("kelp", "kelp_plant", 1, false),
			"oak_leaves":              leafDecayRule,
			"spruce_leaves":           leafDecayRule,
			"birch_leaves":            leafDecayRule,
			"jungle_leaves":           leafDecayRule,
			"acacia_leaves":           leafDecayRule,
			"dark_oak_leaves":         leafDecayRule,
			"mangrove_leaves":         leafDecayRule,
			"cherry_leaves":           leafDecayRule,
			"pale_oak_leaves":         leafDecayRule,
			"azalea_leaves":           leafDecayRule,
			"flowering_azalea_leaves": leafDecayRule,
			"budding_amethyst":        amethystBudRule,
			"brown_mushroom":          mushroomRule,
			"red_mushroom":            mushroomRule,
			"vine":                    vineRule,
			"ice":                     iceMeltRule,
			"snow":                    snowMeltRule,
			"turtle_egg":              turtleEggRule,
			"redstone_ore":            redstoneOreRule,
			"deepslate_redstone_ore":  redstoneOreRule,
			"oak_sapling":             saplingRule,
			"spruce_sapling":          saplingRule,
			"birch_sapling":           saplingRule,
			"jungle_sapling":          saplingRule,
			"acacia_sapling":          saplingRule,
			"dark_oak_sapling":        saplingRule,
			"mangrove_propagule":      propaguleRule,
			"cherry_sapling":          saplingRule,
			"pale_oak_sapling":        saplingRule,
		}
		// WeatheringCopper.isRandomlyTicking = getNext().isPresent() —
		// the oxidized stage is terminal and stays out of the table.
		randRulesMap["pointed_dripstone"] = speleoRule
		randRulesMap["sulfur_spike"] = speleoRule
		for _, fam := range copperFamilies {
			for _, n := range fam[:3] {
				randRulesMap[n] = copperRule
			}
		}
		randRuleFuncs = make([]func(*Server, *dimension, world.Pos, world.Block), 1, len(randRulesMap)+1)
		nameToIdx := make(map[string]uint16, len(randRulesMap))
		for name, fn := range randRulesMap {
			nameToIdx[name] = uint16(len(randRuleFuncs))
			randRuleFuncs = append(randRuleFuncs, fn)
		}
		stateCount := world.StateCount()
		sectionFlagsByState = make([]uint8, stateCount)
		randRuleIdxByState = make([]uint16, stateCount)
		for id := 0; id < stateCount; id++ {
			b := world.Block(id)
			if b == world.Air {
				continue
			}
			name, ok := world.StateOwner(b)
			if !ok {
				continue
			}
			var flags uint8
			if idx := nameToIdx[name]; idx != 0 {
				flags |= secTickable
				randRuleIdxByState[id] = idx
			}
			if !lightPassable[name] {
				flags |= secOpaque
			}
			sectionFlagsByState[id] = flags
		}
	})
}

func randRules() map[string]func(*Server, *dimension, world.Pos, world.Block) {
	initRandRules()
	return randRulesMap
}

func sectionFlagsTable() []uint8 {
	initRandRules()
	return sectionFlagsByState
}

func randRuleTables() ([]uint16, []func(*Server, *dimension, world.Pos, world.Block)) {
	initRandRules()
	return randRuleIdxByState, randRuleFuncs
}

// blockTick handles one scheduled (non-random) block tick. Redstone
// and crop growth scheduling will land here; the only current client
// is the button release a wind-charge burst schedules.
func (s *Server) blockTick(d *dimension, pos world.Pos) {
	blk := d.w.GetBlock(pos)
	name, ok := world.StateOwner(blk)
	if !ok {
		return
	}
	short := strings.TrimPrefix(name, "minecraft:")
	if isLeafBlock(short) {
		s.leafDistanceTick(d, pos)
		return
	}
	if short == "frosted_ice" {
		s.frostedTick(d, pos, blk)
		return
	}
	if short == "fire" {
		s.fireTick(d, pos, blk)
		return
	}
	if short == "water" {
		s.bubbleLiquidTick(d, pos)
		return
	}
	if short == "bubble_column" {
		s.bubbleColumnTick(d, pos)
		return
	}
	if short == "scaffolding" {
		s.scaffoldTick(d, pos, blk)
		return
	}
	if coralLive(short) {
		s.coralTick(d, pos, blk)
		return
	}
	if short == "pointed_dripstone" || short == "sulfur_spike" {
		s.speleoTick(d, pos, blk)
		return
	}
	if short == "cauldron" || short == "water_cauldron" {
		s.cauldronDripTick(d, pos)
		return
	}
	if short == "tripwire" {
		s.tripwireTick(d, pos, blk)
		return
	}
	if isSculkSensor(short) {
		s.sculkSensorTick(d, pos, blk)
		return
	}
	if short == "frogspawn" {
		s.frogspawnTick(d, pos)
		return
	}
	if short == "sniffer_egg" {
		s.snifferEggTick(d, pos)
		return
	}
	if short == "repeater" {
		s.rsDiodeTick(d, pos, blk, short)
		return
	}
	if short == "comparator" {
		// ComparatorBlock.tick = refreshOutputState.
		s.rsCompRefresh(d, pos, blk)
		return
	}
	if short == "lectern" {
		// LecternBlock.tick: the page-turn pulse's 2-tick release.
		s.lecternTick(d, pos)
		return
	}
	if short == "redstone_lamp" {
		// RedstoneLampBlock.tick: the unlatch lands 4 ticks after the
		// signal dropped — but only if it's still dropped.
		lit, _ := world.StateProperty(blk, "lit")
		if lit != "true" || rsHasNeighborSignal(d, pos) {
			return
		}
		if nb, ok := world.WithProperty(blk, "lit", "false"); ok {
			s.rsWriteBlock(d, pos, nb, nb, nil)
		}
		return
	}
	if short == "dispenser" || short == "dropper" {
		s.dispenseFrom(d, pos, blk)
		return
	}
	if short == "observer" {
		// ObserverBlock.tick: a powered observer unpowers; an
		// unpowered one powers and re-arms the un-power 2 ticks out —
		// the 2-tick pulse. Both write flag 2 then
		// updateNeighborsInFront.
		powered := rsPropsOf(blk)("powered") == "true"
		if nb, ok := world.WithProperty(blk, "powered", boolStr(!powered)); ok {
			s.rsWriteBlockFlag2(d, pos, nb)
		}
		if !powered {
			s.ticks.schedule(schedKey{dim: d.name, pos: pos, kind: tickBlock},
				s.TickCount()+2)
		}
		s.rsDiodeUpdateInFront(d, pos, blk)
		return
	}
	if short == "redstone_torch" || short == "redstone_wall_torch" {
		// RedstoneTorchBlock.tick: prune toggles older than
		// RECENT_TOGGLE_TIMER(60), then flip if lit still agrees with
		// the mount's signal after the 2-tick delay. Going dark records
		// a toggle — the 8th inside the window fires the burnout
		// (levelEvent 1502) and re-arms a 160-tick restart; relights
		// are refused while the count stays at the cap.
		lit, _ := world.StateProperty(blk, "lit")
		if lit == "" {
			return
		}
		s.rsTorchPruneToggles(d)
		sig := rsTorchSeesSignal(d, pos, blk)
		if lit == "true" != sig {
			return
		}
		if lit == "true" {
			if nb, ok := world.WithProperty(blk, "lit", "false"); ok {
				s.rsWriteBlock(d, pos, nb, nb, nil)
			}
			if s.rsTorchTooOften(d, pos, true) {
				s.broadcastLevelEvent(d.name, 1502, pos, 0)
				s.ticks.schedule(schedKey{dim: d.name, pos: pos, kind: tickBlock},
					s.TickCount()+160)
			}
			return
		}
		if s.rsTorchTooOften(d, pos, false) {
			return
		}
		if nb, ok := world.WithProperty(blk, "lit", "true"); ok {
			s.rsWriteBlock(d, pos, nb, nb, nil)
		}
		return
	}
	if !strings.HasSuffix(short, "_button") {
		return
	}
	// ButtonBlock.tick: an unpowered button ignores its tick; a powered
	// one releases with the click-off sound.
	if p, _ := world.StateProperty(blk, "powered"); p != "true" {
		return
	}
	nb, ok := world.WithProperty(blk, "powered", "false")
	if !ok {
		return
	}
	// checkPressed(): setBlock -> updateNeighbours -> click_off.
	s.rsWriteBlock(d, pos, nb, nb, func() {
		s.explodeUpdateNeighboursAttached(d, pos, nb)
	})
	s.explodeBlockSound(d, pos, windSoundFamily(short)+"_button.click_off", 1, 1)
}

// randomTickSpeed reads the randomTickSpeed game rule.
func (s *Server) randomTickSpeed() int {
	s.rulesMu.RLock()
	defer s.rulesMu.RUnlock()
	v, ok := s.gameRules["minecraft:random_tick_speed"]
	if !ok {
		return 3
	}
	n := 0
	for _, c := range v {
		if c < '0' || c > '9' {
			return 3
		}
		n = n*10 + int(c-'0')
	}
	if n < 0 {
		return 0
	}
	return n
}
