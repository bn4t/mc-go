package server

import (
	"cmp"
	"slices"
	"sync/atomic"

	"mc-go/internal/world"
)

// On 26.2 a hopper placed before its furnace can supply the current
// cook tick. Replacing either block moves it behind the survivor. The
// stores have separate locks, so assign one sequence across both.
type storageTickOrder struct {
	revision atomic.Uint64
	// Only the simulation reads or rebuilds the ordered view. Stable
	// dimensions pay no per-frame sort or snapshot allocation.
	built   uint64
	entries []storageTick
}
type storageTick struct {
	order   uint64
	pos     world.Pos
	furnace *furnaceData
	hopper  *hopperData
}

func (d *dimension) orderedStorage() []storageTick {
	ticks := &d.storageTicks
	generation := ticks.revision.Load()
	if generation != ticks.built {
		clear(ticks.entries)
		entries := ticks.entries[:0]
		d.furnaces.mu.Lock()
		for pos, f := range d.furnaces.furnaces {
			entries = append(entries, storageTick{order: f.tickOrder, pos: pos, furnace: f})
		}
		d.furnaces.mu.Unlock()
		d.hoppers.mu.Lock()
		for pos, h := range d.hoppers.hoppers {
			entries = append(entries, storageTick{order: h.tickOrder, pos: pos, hopper: h})
		}
		d.hoppers.mu.Unlock()
		slices.SortFunc(entries, func(a, b storageTick) int { return cmp.Compare(a.order, b.order) })
		ticks.entries, ticks.built = entries, generation
	}
	return ticks.entries
}

func (s *Server) storageTickStep() {
	for _, d := range s.dims {
		entries := d.orderedStorage()
		if len(entries) == 0 {
			continue
		}
		drops := s.hopperDrops(d)
		for _, e := range entries {
			// A transfer can trigger a neighbor update. Skip a removed
			// instance and leave new registrations for the next tick.
			changed := d.storageTicks.revision.Load() != d.storageTicks.built
			if e.furnace != nil {
				if !changed || s.peekFurnace(d, e.pos) == e.furnace {
					s.furnaceTick(d, e.pos, e.furnace)
				}
			} else if !changed || s.peekHopper(d, e.pos) == e.hopper {
				s.hopperTick(d, e.pos, e.hopper, drops[e.pos])
			}
		}
	}
}
