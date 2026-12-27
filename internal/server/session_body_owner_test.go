package server

import (
	"sync"
	"testing"
)

func TestSessionBodyOwnerTransitions(t *testing.T) {
	var s Server
	one, two := &Session{id: 1}, &Session{id: 2}
	one.setEntityID(9)
	s.sessions.Store(one.id, one)
	s.sessions.Store(two.id, two)
	check := func(id int32, want *Session) {
		t.Helper()
		if owner := s.sessions.bodyOwner(id); owner != want || s.sessionByEntityID(id) != want {
			t.Fatalf("body %d: indexed %p owner %p want %p", id, owner, s.sessionByEntityID(id), want)
		}
	}
	check(9, one)
	check(0, nil)
	one.setEntityID(0)
	check(9, nil)
	two.setEntityID(9)
	one.setEntityID(10)
	check(9, two)
	check(10, one)
	s.sessions.Delete(one.id)
	check(10, nil)
	s.sessions.Store(one.id, one)
	// A replacement can reuse the connection key and take the old body's
	// ID during an owner action. The retiring binding cannot evict it.
	next := &Session{id: one.id}
	next.setEntityID(9)
	s.sessions.Store(next.id, next)
	s.sessions.Delete(two.id)
	check(9, next)
	check(10, nil)
	old := one.entityID.Load()
	one.setEntityID(9)
	s.sessions.Delete(next.id)
	check(9, nil)
	check(old, nil)
	if len(s.sessions.bodies) != 0 {
		t.Fatal("retained an owner")
	}
}

func TestSessionBodyOwnerConcurrent(t *testing.T) {
	var s Server
	q := &Session{id: 1}
	s.sessions.Store(q.id, q)
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 2000 {
			q.setEntityID(int32(i % 9))
		}
	})
	wg.Go(func() {
		for range 500 {
			s.sessions.Delete(q.id)
			s.sessions.Store(q.id, q)
		}
	})
	wg.Go(func() {
		for i := range 2000 {
			if p := s.sessionByEntityID(int32(i % 9)); p != nil && p != q {
				t.Error("unrelated body")
			}
		}
	})
	wg.Wait()
	q.setEntityID(77)
	if len(s.sessions.bodies) != 1 || s.sessions.bodyOwner(77) != q {
		t.Fatal("incomplete replacement")
	}
	s.sessions.Delete(q.id)
	if len(s.sessions.bodies) != 0 {
		t.Fatal("stale after detach")
	}
}
