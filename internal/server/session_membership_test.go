package server

import (
	"slices"
	"sync"
	"testing"
)

func TestConnectionMembership(t *testing.T) {
	s := &Server{}
	d := &s.sessions
	first := &Session{id: 1}
	later := &Session{id: 40}
	newFirst := &Session{id: 3}
	players := func(want ...*Session) {
		t.Helper()
		got := s.playSessionsOrdered()
		if !slices.Equal(got, want) {
			t.Fatalf("order or protocol state changed, got %d, want %d", len(got), len(want))
		}
		if len(got) != 0 {
			clear(got)
		}
	}
	players()
	d.Range(func(k, v any) bool { t.Fatal("nonempty new directory"); return false })
	later.state.Store(StatePlay)
	first.state.Store(StateLogin)
	d.Store("later", later)
	d.Store(8, first)
	players(later)
	old := d.snapshot()
	first.state.Store(StatePlay)
	players(first, later)
	later.state.Store(StateLogin)
	players(first)
	d.Store(8, first)
	d.Delete("absent")
	if d.snapshot() != old {
		t.Fatal("unnecessary rebuild")
	}
	later.state.Store(StatePlay)
	players(first, later)
	newFirst.state.Store(StatePlay)
	calls := 0
	d.Range(func(k, v any) bool {
		calls++
		if k == 8 && v != first || k == "later" && v != later {
			t.Fatal("mismatched entry")
		}
		d.Store(8, newFirst)
		players(newFirst, later)
		d.Delete("later")
		d.Range(func(key, value any) bool {
			if key != 8 || value != newFirst {
				t.Fatal("nested range still sees old membership")
			}
			return true
		})
		return false
	})
	if calls != 1 || d.snapshot() == old || len(old.entries) != 2 || !slices.Equal(old.ordered, []*Session{first, later}) {
		t.Fatal("earlier traversal or result changed")
	}
	players(newFirst)
	d.Delete(8)
	players()
	if len(d.snapshot().entries) != 0 {
		t.Fatal("detached connection retained")
	}
}

func TestConnectionMembershipConcurrent(t *testing.T) {
	s := &Server{}
	d := &s.sessions
	var clients [24]*Session
	for i := range clients {
		clients[i] = &Session{id: int64(i + 1)}
		clients[i].state.Store(StatePlay)
		d.Store(i, clients[i])
	}
	var group sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		group.Go(func() {
			<-start
			for range 256 {
				selected := s.playSessionsOrdered()
				for i, q := range selected {
					if i > 0 && q.id <= selected[i-1].id {
						t.Error("unordered or duplicate session")
						return
					}
				}
				slices.Reverse(selected)
				seen := uint32(0)
				d.Range(func(k, v any) bool {
					i := k.(int)
					if seen&(1<<i) != 0 || clients[i] != v {
						t.Error("invalid directory entry")
						return false
					}
					seen |= 1 << i
					return true
				})
			}
		})
	}
	close(start)
	for i := range 512 {
		k := i % len(clients)
		d.Delete(k)
		d.Store(k, clients[k])
	}
	group.Wait()
	if !slices.Equal(s.playSessionsOrdered(), clients[:]) {
		t.Fatal("last published order stale")
	}
}

func BenchmarkConnectionMembership(b *testing.B) {
	s := &Server{}
	for i := range 1000 {
		q := &Session{id: int64(i + 1)}
		q.state.Store(StatePlay)
		s.track(q)
	}
	check := func(q *Session) bool { return q.state.Load() == StatePlay }
	for _, c := range []struct {
		name string
		scan func(func(any, any) bool)
	}{{"map", s.sessions.entries.Range}, {"snapshot", s.sessions.Range}} {
		b.Run(c.name, func(b *testing.B) {
			count := 0
			each := func(_, v any) bool {
				if check(v.(*Session)) {
					count++
				}
				return true
			}
			c.scan(each)
			b.ReportAllocs()
			for b.Loop() {
				count = 0
				c.scan(each)
				if count != 1000 {
					b.Fatal(count)
				}
			}
		})
	}
}
