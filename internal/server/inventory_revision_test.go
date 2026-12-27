package server

import "testing"

func TestInventoryRevisionWriters(t *testing.T) {
	q := &Session{}
	q.setSlot(12, 1, 3)
	if !q.refreshInventorySnapshot() {
		t.Fatal("missing first publication")
	}
	before := q.invSnapRevision
	q.setSlot(12, 1, 4)
	q.setSlot(12, 1, 3)
	q.invMu.Lock()
	q.carried = ItemStack{ID: 2, Count: 1}
	q.invMu.Unlock()
	if q.refreshInventorySnapshot() || before == q.invSnapRevision || q.invSnapRevision != q.invMu.revision {
		t.Fatal("unchanged slots must consume the new revision without firing")
	}
	before = q.invSnapRevision
	s := &Server{}
	for range 16 {
		_ = q.stackAt(12)
		s.playerWearsAny(q, nil)
		s.frostWalkerStep(q, 0, 0, 0, true)
		if q.refreshInventorySnapshot() || q.invSnapRevision != before {
			t.Fatal("read-only access invalidated the snapshot")
		}
	}
	q.setSlot(12, 1, 0)
	if q.invSnap[12].Count != 3 || !q.refreshInventorySnapshot() || !q.invSnap[12].Empty() || q.refreshInventorySnapshot() {
		t.Fatal("removal must publish once")
	}
}

func TestInventoryRevisionConcurrentWrite(t *testing.T) {
	q := &Session{}
	q.refreshInventorySnapshot()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := int32(1); i <= 128; i++ {
			q.invMu.Lock()
			q.inv[0].MapID, q.inv[slotOffhand].MapID = i, i
			q.invMu.Unlock()
		}
	}()
	for range 128 {
		q.refreshInventorySnapshot()
		if q.invSnap[0].MapID != q.invSnap[slotOffhand].MapID {
			t.Fatal("partially published writer")
		}
	}
	<-done
	q.refreshInventorySnapshot()
	if q.invSnap[0].MapID != 128 || q.invSnap != q.inv || q.refreshInventorySnapshot() {
		t.Fatal("missed final component change")
	}
}

func BenchmarkInventoryRevisionFrame(b *testing.B) {
	players := make([]*Session, 512)
	for i := range players {
		q := &Session{}
		q.setSlot(36, 1, 64)
		q.refreshInventorySnapshot()
		players[i] = q
	}
	for _, name := range []string{"compare", "revision"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for _, q := range players {
					if name == "compare" {
						// Require the same full comparison as a possible write.
						q.invSnapRevision--
					}
					if q.refreshInventorySnapshot() {
						b.Fatal("unchanged slots")
					}
				}
			}
		})
	}
}
