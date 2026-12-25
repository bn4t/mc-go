package server

import (
	"math"
	"testing"
)

func TestSulfurCubeTimerInputs(t *testing.T) {
	e := &Entity{Type: mustEntityType("sulfur_cube"), Living: true}
	if v := e.sulfurTimers(); v.pickup != 0 || v.fuse != -1 || v.maxFuse != -1 {
		t.Fatalf("constructor %+v", v)
	}
	for _, tc := range []struct {
		pickup, fuse, flag any
		delay, left        int32
		bucket             bool
	}{
		{int32(4), int32(5), int8(1), 4, 5, true},
		{nil, nil, nil, 0, -1, false},
		{int8(0), int32(0), int32(256), 0, 0, false},
		{float64(-3.25), float32(5.5), int32(257), -4, 5, true},
		{int64(4294967297), int64(2147483648), int8(-1), 1, math.MinInt32, true},
		{"4", "5", "yes", 0, -1, false},
	} {
		loadSulfurFields(e, tc.pickup, tc.fuse, tc.flag)
		v := e.sulfurTimers()
		if v.pickup != tc.delay || v.fuse != tc.left || v.maxFuse != tc.left || e.FromBucket != tc.bucket {
			t.Fatalf("inputs %+v timers %+v bucket %v", tc, v, e.FromBucket)
		}
		m := entitySaveMap(e, 0, nil).m
		if m["pickup_timer"] != tc.delay || m["fuse"] != tc.left || m["from_bucket"] != nbtBool(tc.bucket) || m["FromBucket"] != nil || m["CanPickUpLoot"] != int8(1) {
			t.Fatalf("bad save for %+v: %v", tc, m)
		}
	}
}

func TestSulfurCubeTimerReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"sulfur_cube", "1", "2", "1", `{Size:1,NoGravity:1b,NoAI:1b,from_bucket:1b,pickup_timer:7,fuse:30,equipment:{body:{id:"minecraft:stone",count:1}}}`})
	find := func(s *Server) *Entity {
		t.Helper()
		for _, q := range s.entities.All() {
			if q.Type == mustEntityType("sulfur_cube") {
				e, ok := s.entities.GetPtr(q.ID)
				if ok {
					return e
				}
			}
		}
		t.Fatal("no sulfur cube")
		return nil
	}
	e := find(s)
	check := func(e *Entity, left, initial int32) {
		t.Helper()
		v := e.sulfurTimers()
		if v.fuse != left || v.maxFuse != initial || v.pickup != 7 || !e.FromBucket || e.BodyItem.Empty() || entitySaveMap(e, 0, nil).m["CanPickUpLoot"] != int8(0) {
			t.Fatalf("timers=%+v bucket=%v item=%v want %d/%d", v, e.FromBucket, e.BodyItem, left, initial)
		}
	}
	check(e, 30, 30)
	for range 3 {
		s.mobTickStep()
	}
	check(e, 27, 30)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	if err := cold.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	enforceSession(t, cold, "P")
	same := find(cold)
	if same.UUID != e.UUID {
		t.Fatal("identity changed")
	}
	check(same, 27, 27)
}
