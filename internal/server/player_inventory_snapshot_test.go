package server

import "testing"

func TestPlayerInventorySnapshot(t *testing.T) {
	q := &Session{}
	if !q.refreshInventorySnapshot() || !q.invSnapOK || q.refreshInventorySnapshot() {
		t.Fatal("empty inventory must publish exactly once")
	}
	for i := range q.inv {
		q.setStack(int16(i), ItemStack{ID: 1, Count: int32(i + 1)})
		if !q.refreshInventorySnapshot() || q.invSnap != q.inv || q.refreshInventorySnapshot() {
			t.Fatal("slot", i)
		}
		q.invMu.Lock()
		q.inv[i].MapID = 12
		q.invMu.Unlock()
		if q.invSnap[i].MapID != 0 || !q.refreshInventorySnapshot() || q.invSnap[i].MapID != 12 {
			t.Fatal("component", i)
		}
	}
	q.invSnapOK = false
	if !q.refreshInventorySnapshot() {
		t.Fatal("invalidated snapshot was skipped")
	}
}

func BenchmarkStableInventorySnapshot(b *testing.B) {
	q := &Session{}
	q.refreshInventorySnapshot()
	b.ReportAllocs()
	for b.Loop() {
		if q.refreshInventorySnapshot() {
			b.Fatal("unchanged")
		}
	}
}
