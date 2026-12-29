package server

import (
	"sync"

	"mc-go/internal/world"
)

// analyzedColumnFacts contains independent summaries of one detached canonical
// column. Counts use exact Air identity, section flags use block-name rules,
// and sky tops use blocksSky; none of these predicates substitutes for another.
type analyzedColumnFacts struct {
	sectionFlags []uint8
	nonEmpty     []int
	skyTops      [256]int32
}

// columnSkyBlocking is a private classification bit beside the section flags.
const columnSkyBlocking uint8 = 1 << 2

var (
	columnClassOnce sync.Once
	columnClasses   []uint8
)

func columnStateClasses() []uint8 {
	columnClassOnce.Do(func() {
		columnClasses = make([]uint8, world.StateCount())
		rules := randRules()
		for i := range columnClasses {
			state := world.Block(i)
			name, ok := world.StateOwner(state)
			if state == world.Air || !ok {
				continue
			}
			var bits uint8
			if _, ok := rules[name]; ok {
				bits |= secTickable
			}
			if !lightPassable[name] {
				bits |= secOpaque
			}
			if blocksSky(state) {
				bits |= columnSkyBlocking
			}
			columnClasses[i] = bits
		}
	})
	return columnClasses
}

// analyzeColumnFacts reads a whole number of sections in FillBox order (x, z,
// then y). It retains no input references and touches no live world or caches.
func analyzeColumnFacts(states []world.Block, minY int) analyzedColumnFacts {
	facts := analyzedColumnFacts{
		sectionFlags: make([]uint8, len(states)/4096),
		nonEmpty:     make([]int, len(states)/4096),
	}
	emptyTop := int32(minY - 1)
	for i := range facts.skyTops {
		facts.skyTops[i] = emptyTop
	}
	classes := columnStateClasses()
	for i := len(states) - 1; i >= 0; i-- {
		b := states[i]
		if b == world.Air {
			continue
		}
		sec := i / 4096
		facts.nonEmpty[sec]++
		if b >= world.Block(len(classes)) {
			continue
		}
		bits := classes[b]
		facts.sectionFlags[sec] |= bits & (secTickable | secOpaque)
		column := i % 256
		if bits&columnSkyBlocking != 0 && facts.skyTops[column] == emptyTop {
			facts.skyTops[column] = int32(minY + i/256)
		}
	}
	return facts
}

// prepareColumnFactsOwned fuses cold skylight-column preparation under the
// simulation owner. Existing light entries remain the authoritative running
// values: writes can have updated them independently, so install only absent
// entries. Publication takes lightMu before randMu; section-only lookups never
// retain randMu while acquiring light state.
func (s *Server) prepareColumnFactsOwned(d *dimension, cx, cz int) {
	if !d.skylight {
		return
	}
	d.lightMu.Lock()
	defer d.lightMu.Unlock()
	ck := [2]int{cx, cz}
	_, countsWarm := d.nonEmptyCnt[ck]
	_, topsWarm := d.skyTops[ck]
	randWarm := true
	if s.randColumns != nil {
		s.randMu.Lock()
		column := s.randColumns[randColumnKey{dim: d.name, x: cx, z: cz}]
		firstCold, _ := nextSectionWithFlag(column, 0, d.sections(), 0, true)
		randWarm = firstCold == d.sections()
		s.randMu.Unlock()
	}
	if countsWarm && topsWarm && randWarm {
		return
	}
	facts := analyzeColumnFacts(readLightColumn(d, cx, cz), d.minY)
	if !countsWarm {
		if d.nonEmptyCnt == nil {
			d.nonEmptyCnt = make(map[[2]int]map[int]int)
		}
		counts := make(map[int]int, len(facts.nonEmpty))
		for sec, count := range facts.nonEmpty {
			counts[sec] = count
		}
		d.nonEmptyCnt[ck] = counts
	}
	if !topsWarm {
		if d.skyTops == nil {
			d.skyTops = make(map[[2]int]*[256]int32)
		}
		tops := facts.skyTops
		d.skyTops[ck] = &tops
	}
	s.randMu.Lock()
	defer s.randMu.Unlock()
	if s.randColumns == nil {
		return
	}
	column := s.randColumnLocked(d, randColumnKey{dim: d.name, x: cx, z: cz}, true)
	for sec, flags := range facts.sectionFlags {
		if column.flags(sec)&secFlagsKnown == 0 {
			column.store(sec, flags|secFlagsKnown)
		}
	}
}

// readLightColumn reads one whole column in FillBox order into the dimension's
// scratch buffer. The caller holds lightMu and must not retain the result.
func readLightColumn(d *dimension, cx, cz int) []world.Block {
	blockCount := 256 * d.height
	states := d.columnFactsScratch
	if cap(states) < blockCount {
		states = make([]world.Block, blockCount)
		// Bound retained storage to one built-in Overworld column.
		if blockCount <= 256*Height {
			d.columnFactsScratch = states
		}
	}
	states = states[:blockCount]
	d.w.FillBox(
		world.Pos{X: cx * 16, Y: d.minY, Z: cz * 16},
		world.Pos{X: cx*16 + 15, Y: d.minY + d.height - 1, Z: cz*16 + 15},
		states,
	)
	return states
}
