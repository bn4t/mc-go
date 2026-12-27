package server

import "math/bits"

// Classify 64 sections at once. All readers and writers hold randMu.
// A cleared known bit spends a cold scan only if the caller has budget.
// Keep the masks together so later sections in this same column see an
// earlier rule's changes without a new column lookup or snapshot.
type sectionMask struct{ known, tickable, opaque uint64 }
type sectionRow []sectionMask

func (r sectionRow) flags(section int) uint8 {
	if section < 0 || section>>6 >= len(r) {
		return 0
	}
	m := &r[section>>6]
	bit := uint64(1) << uint(section&63)
	if m.known&bit == 0 {
		return 0
	}
	flags := secFlagsKnown
	if m.tickable&bit != 0 {
		flags |= secTickable
	}
	if m.opaque&bit != 0 {
		flags |= secOpaque
	}
	return flags
}

func (r sectionRow) store(section int, flags uint8) {
	m := &r[section>>6]
	bit := uint64(1) << uint(section&63)
	m.known &^= bit
	m.tickable &^= bit
	m.opaque &^= bit
	if flags&secFlagsKnown == 0 {
		return
	}
	m.known |= bit
	if flags&secTickable != 0 {
		m.tickable |= bit
	}
	if flags&secOpaque != 0 {
		m.opaque |= bit
	}
}

// Return the first matching section in [start,end), optionally including
// unclassified sections. Zero flag searches for cold entries only.
func nextSectionWithFlag(column sectionRow, start, end int, flag uint8, scanCold bool) (section int, warm bool) {
	for start < end {
		i := start >> 6
		if i >= len(column) {
			if scanCold {
				return start, false
			}
			break
		}
		m := &column[i]
		var visit uint64
		if flag&secTickable != 0 {
			visit = m.tickable
		}
		if flag&secOpaque != 0 {
			visit |= m.opaque
		}
		if scanCold {
			visit |= ^m.known
		}
		visit &= ^uint64(0) << uint(start&63)
		if visit != 0 {
			first := bits.TrailingZeros64(visit)
			section = i*64 + first
			if section >= end {
				break
			}
			return section, m.known&(uint64(1)<<uint(first)) != 0
		}
		start = (i + 1) * 64
	}
	return end, false
}
