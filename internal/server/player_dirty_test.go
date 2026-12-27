package server

import (
	"sync"
	"testing"

	"mc-go/api/player"
)

func dirtyTestRecord(s *Server, id byte) *playerRecord {
	p := &playerRecord{incarnation: player.ID{id}, core: s, bodyWithdrawn: true}
	p.active.Store(true)
	s.players[p.ID()] = p
	return p
}

func TestPlayerDirtyCoalescing(t *testing.T) {
	s := &Server{players: make(map[player.ID]*playerRecord)}
	a, b := dirtyTestRecord(s, 1), dirtyTestRecord(s, 2)
	a.setEntityID(4)
	a.setEntityID(5)
	if s.playerDirtyOne != a || s.playerDirty != nil || a.published.Load() != nil {
		t.Fatal("single change should stay pending")
	}
	s.flushPlayerUpdatesOwned()
	if got := a.published.Load(); got == nil || got.EntityID != 5 || s.playerRevision != 1 {
		t.Fatal("final change missing")
	}
	a.setEntityID(5)
	s.flushPlayerUpdatesOwned()
	if s.playerRevision != 1 {
		t.Fatal("unchanged record published")
	}
	a.setEntityID(6)
	b.setEntityID(7)
	b.setEntityID(8)
	a.setEntityID(9)
	if s.playerDirtyOne != nil || len(s.playerDirty) != 2 {
		t.Fatal("lost or duplicate change")
	}
	s.flushPlayerUpdatesOwned()
	if a.published.Load().EntityID != 9 || b.published.Load().EntityID != 8 || s.playerRevision != 3 {
		t.Fatal("both changes required")
	}
	a.setEntityID(0)
	s.deactivatePlayerPresenceOwned(a, "stop")
	a.markStateDirty()
	if s.playerDirtyOne != nil || a.published.Load() != nil {
		t.Fatal("inactive record retained")
	}
	b.setEntityID(10)
	c := dirtyTestRecord(s, 3)
	c.setEntityID(11)
	s.deactivatePlayerPresenceOwned(b, "stop")
	if len(s.playerDirty) != 1 {
		t.Fatal("retirement lost surviving change")
	}
	s.flushPlayerUpdatesOwned()
	if b.published.Load() != nil || c.published.Load().EntityID != 11 || s.playerRevision != 4 {
		t.Fatal("publication after retirement")
	}
	c.setEntityID(12)
	dirtyTestRecord(s, 3)
	s.flushPlayerUpdatesOwned()
	if s.playerRevision != 4 {
		t.Fatal("superseded incarnation published")
	}
}

func TestPlayerDirtyConcurrent(t *testing.T) {
	s := &Server{players: make(map[player.ID]*playerRecord)}
	var wg sync.WaitGroup
	for i := range 12 {
		p := dirtyTestRecord(s, byte(i+1))
		wg.Go(func() {
			for range 384 {
				p.markStateDirty()
			}
		})
	}
	for range 256 {
		s.flushPlayerUpdatesOwned()
	}
	wg.Wait()
	s.flushPlayerUpdatesOwned()
	if s.playerRevision != 12 || s.playerDirty != nil || s.playerDirtyOne != nil {
		t.Fatal("lost or duplicate revisions")
	}
}

func BenchmarkPlayerDirtyCommit(b *testing.B) {
	s := &Server{players: make(map[player.ID]*playerRecord)}
	p := dirtyTestRecord(s, 1)
	b.ReportAllocs()
	var id int32
	for b.Loop() {
		id++
		p.setEntityID(id)
		p.markStateDirty()
		s.flushPlayerUpdatesOwned()
	}
	if got := p.published.Load(); got == nil || got.EntityID != id {
		b.Fatal("commit")
	}
}
