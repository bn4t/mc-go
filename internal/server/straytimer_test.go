package server

import "testing"

func TestStrayTimerValues(t *testing.T) {
	e := &Entity{Type: mustEntityType("skeleton"), Dim: dimOverworld, Living: true}
	for _, tc := range []struct {
		raw  any
		want int32
	}{
		{nil, -1}, {int8(0), 0}, {int32(8), 8}, {int32(-1), -1}, {int16(-2), -2}, {"42", -1}, {float64(-1.25), -2}, {float32(5.75), 5}, {int64(4294967295), -1}, {int64(2147483648), -2147483648}, {float64(2147483649), 2147483647}, {map[string]any{}, -1},
	} {
		was := e.FreezeConv
		e.MetaDirty = false
		e.loadStrayTimer(tc.raw)
		if got := entitySaveMap(e, 0, nil).m["StrayConversionTime"]; got != tc.want || e.FreezeConv != (tc.want != -1) || e.MetaDirty != (e.FreezeConv != was) {
			t.Fatalf("raw %#v writes %#v armed %v dirty %v, want %d from %v", tc.raw, got, e.FreezeConv, e.MetaDirty, tc.want, was)
		}
	}
	for _, kind := range []string{"stray", "bogged", "wither_skeleton"} {
		e.Type = mustEntityType(kind)
		if v, ok := entitySaveMap(e, 0, nil).m["StrayConversionTime"]; ok {
			t.Fatalf("unexpected %s timer %v", kind, v)
		}
	}
}

func TestStrayTimerPassengerReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"pig", "1", "2", "1", `{NoAI:1b,NoGravity:1b,Passengers:[{id:"minecraft:skeleton",NoAI:1b,StrayConversionTime:19}]}`})
	check := func(s *Server) {
		t.Helper()
		riders := 0
		for _, e := range s.entities.All() {
			if e.Type != mustEntityType("skeleton") {
				continue
			}
			riders++
			if e.Riding == 0 || !e.NoAI || !e.FreezeConv || e.ConversionTime != 19 || e.ExtraNBT["StrayConversionTime"] != nil {
				t.Fatalf("riding %d NoAI %v timer %v/%d extras %v", e.Riding, e.NoAI, e.FreezeConv, e.ConversionTime, e.ExtraNBT)
			}
		}
		if riders != 1 {
			t.Fatalf("got %d skeletons", riders)
		}
	}
	check(s)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	if err := cold.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	check(cold)
}
