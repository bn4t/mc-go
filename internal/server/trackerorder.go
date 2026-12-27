package server

import (
	"cmp"
	"maps"
	"slices"
)

// The order of a tracker pass depends on earlier insertions, including
// entities that have since disappeared. Keep the slot layout alongside
// the manager's normal ID lookup. Zero is never an assigned server ID.
type trackerSlots struct {
	ids   []int32
	count int
}

func (t *trackerSlots) put(id int32) {
	mask := len(t.ids) - 1
	pos := int(fastutilMix(id)) & mask
	for t.ids[pos] != 0 {
		pos = (pos + 1) & mask
	}
	t.ids[pos] = id
}

func (t *trackerSlots) resize(size int) {
	old := t.ids
	t.ids = make([]int32, size)
	for _, id := range slices.Backward(old) {
		if id != 0 {
			t.put(id)
		}
	}
}

func (t *trackerSlots) add(id int32) {
	if len(t.ids) == 0 {
		t.resize(32)
	}
	t.put(id)
	t.count++
	if t.count > len(t.ids)*3/4 {
		t.resize(2 * len(t.ids))
	}
}

func (t *trackerSlots) remove(id int32) {
	if id == 0 || t == nil || t.count == 0 {
		return
	}
	mask := len(t.ids) - 1
	pos := int(fastutilMix(id)) & mask
	for t.ids[pos] != id {
		if t.ids[pos] == 0 {
			return
		}
		pos = (pos + 1) & mask
	}
	t.ids[pos] = 0
	t.count--
	// Reinsert just the cluster following the gap. Lookups must never
	// reach an empty slot before the key they are trying to find.
	for pos = (pos + 1) & mask; t.ids[pos] != 0; pos = (pos + 1) & mask {
		next := t.ids[pos]
		t.ids[pos] = 0
		t.put(next)
	}
	if len(t.ids) > 32 && t.count < len(t.ids)*3/16 {
		t.resize(len(t.ids) / 2)
	}
}

func (t *trackerSlots) order() []int32 {
	if t == nil {
		return nil
	}
	out := make([]int32, 0, t.count)
	for _, id := range slices.Backward(t.ids) {
		if id != 0 {
			out = append(out, id)
		}
	}
	return out
}

// All membership changes run under the manager lock.
func (m *Manager) addTrackerLocked(e *Entity) {
	if m.trackers == nil {
		m.trackers = map[string]*trackerSlots{}
	}
	t := m.trackers[e.Dim]
	if t == nil {
		t = &trackerSlots{}
		m.trackers[e.Dim] = t
	}
	t.add(e.ID)
	e.trackerDim = e.Dim
}

func (m *Manager) dropTrackerLocked(e *Entity) {
	if e.trackerDim != "" {
		m.trackers[e.trackerDim].remove(e.ID)
		e.trackerDim = ""
	}
}

// Loading a column and changing dimension can update several entities
// together between two passes. Leave unchanged slots alone.
func (m *Manager) refreshTrackersLocked() {
	var changed []*Entity
	for _, e := range m.byID {
		dim := e.Dim
		if e.Dormant || e.presenceOnly {
			dim = ""
		}
		if e.trackerDim != dim {
			changed = append(changed, e)
		}
	}
	slices.SortFunc(changed, func(a, b *Entity) int { return cmp.Compare(a.ID, b.ID) })
	for _, e := range changed {
		m.dropTrackerLocked(e)
	}
	for _, e := range changed {
		if !e.Dormant && !e.presenceOnly {
			m.addTrackerLocked(e)
		}
	}
}

func (m *Manager) trackerSnapshot() []*Entity {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshTrackersLocked()
	out := make([]*Entity, 0, len(m.byID))
	for _, dim := range slices.Sorted(maps.Keys(m.trackers)) {
		for _, id := range slices.Backward(m.trackers[dim].ids) {
			if id != 0 {
				out = append(out, m.byID[id])
			}
		}
	}
	return out
}

// A running or stepped frame publishes the last positions of airborne
// projectiles and primed charges, plus pending vehicle wobble, before play_time advances.
// Leave movement and decay for the simulation. A standalone game tick
// can still publish pending state immediately before updating it.
func (s *Server) trackBeforePlayerFrame() {
	arrow, spectral := mustEntityType("arrow"), mustEntityType("spectral_arrow")
	trident, rocket := mustEntityType("trident"), mustEntityType("firework_rocket")
	tnt := mustEntityType("tnt")
	for _, e := range s.entities.trackerSnapshot() {
		if e.Dying {
			continue
		}
		s.flushVehicleMetadata(e)
		switch e.Type {
		case tnt:
			if !e.Dormant && s.mobInSimulationRange(e) {
				s.mobSyncFlush(e)
				e.projectileTracked = true
			}
		case arrow, spectral, trident, rocket:
			s.mobSyncFlush(e)
			e.projectileTracked = true
		}
	}
}
