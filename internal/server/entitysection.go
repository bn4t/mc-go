package server

import (
	"cmp"
	"slices"
)

// Section lookups visit the signed packed keys in increasing order.
// X occupies the sign bit. The Z and Y fields wrap at zero.
func packedSectionKey(x, y, z int) int64 {
	return int64(x&0x3fffff)<<42 | int64(z&0x3fffff)<<20 | int64(y&0xfffff)
}

// Entry order within the active 16-block section is independent of
// tracker updates. Leaving and returning between two sends still moves
// a mob to the end of that section. A short move within it does not.
func (m *Manager) noteMobSection(e *Entity) {
	if !e.Living || e.Type == EntityTypePlayer {
		return
	}
	pos := sectOf(e.X, e.Y, e.Z)
	key := packedSectionKey(pos[0], pos[1], pos[2])
	if e.sectionEntry == 0 || e.sectionKey != key {
		e.sectionKey = key
		e.sectionEntry = m.nextSectionEntry.Add(1)
	}
}

// A charged creeper awards at most one head. The first eligible
// victim in the area query receives it, even if another is closer.
func orderBlastVictims(mobs []*Entity) {
	slices.SortFunc(mobs, compareSectionEntries)
}

func compareSectionEntries(a, b *Entity) int {
	if a.sectionKey != b.sectionKey {
		return cmp.Compare(a.sectionKey, b.sectionKey)
	}
	return cmp.Compare(a.sectionEntry, b.sectionEntry)
}
