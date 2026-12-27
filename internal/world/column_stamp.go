package world

import "sync/atomic"

// The number of counters stays fixed as players explore. Distant chunks
// can share a counter, which only makes a reader refresh early. Drop
// the entire table when a region import replaces terrain in bulk.
type columnRevisions [4096]atomic.Uint64

func revisionSlot(x, z int) uint16 {
	h := uint32(x)*0x9e3779b1 ^ uint32(z)*0x85ebca77
	return uint16((h ^ (h >> 16)) & 4095)
}

// ColumnStamp checks whether a small terrain read can still be reused.
// It covers whole chunk columns, including all heights. It retains only
// the revision table, not the world, active workers or terrain data.
type ColumnStamp struct {
	table  *columnRevisions
	values [4]uint64
	slots  [4]uint16
	n      uint8
}

// StampColumns starts a read covering inclusive block coordinates in
// at most two chunks per axis. An empty or larger set cannot be reused.
// Capture before the first read and recheck at the point of use.
// As with GetBlock, the simulation owner serializes gameplay writes.
func (w *World) StampColumns(x0, z0, x1, z1 int) ColumnStamp {
	if x0 > x1 || z0 > z1 {
		return ColumnStamp{}
	}
	x0, z0, x1, z1 = x0>>4, z0>>4, x1>>4, z1>>4
	if x1-x0 > 1 || z1-z0 > 1 {
		return ColumnStamp{}
	}
	table := w.revisions.Load()
	for table == nil {
		w.revisions.CompareAndSwap(nil, new(columnRevisions))
		table = w.revisions.Load()
	}
	stamp := ColumnStamp{table: table}
	for x := x0; x <= x1; x++ {
		for z := z0; z <= z1; z++ {
			i := revisionSlot(x, z)
			stamp.slots[stamp.n] = i
			stamp.values[stamp.n] = table[i].Load()
			stamp.n++
		}
	}
	return stamp
}

func (stamp *ColumnStamp) Current(w *World) bool {
	if stamp.table == nil || stamp.table != w.revisions.Load() {
		return false
	}
	for i := range stamp.n {
		if stamp.table[stamp.slots[i]].Load() != stamp.values[i] {
			return false
		}
	}
	return true
}
