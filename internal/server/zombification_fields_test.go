package server

import "testing"

func TestZombificationFieldWidths(t *testing.T) {
	var e Entity
	for _, tc := range []struct {
		flag, counter any
		immune        bool
		elapsed       int32
	}{
		{int8(-1), int32(301), true, 301},
		{int16(256), int64(4294967295), false, -1},
		{int32(257), float64(-3.5), true, -4},
		{float32(.9), float32(44.9), false, 44},
		{"true", "4", false, 0},
		{int8(1), int8(1), true, 1},
		{nil, nil, false, 0},
	} {
		loadZombificationFields(&e, tc.flag, tc.counter)
		if e.ImmuneToZombification != tc.immune || e.TimeInOverworld != tc.elapsed {
			t.Fatalf("inputs %v/%v produced %t/%d", tc.flag, tc.counter, e.ImmuneToZombification, e.TimeInOverworld)
		}
	}
}

func TestZombificationPassengerReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"pig", "1", "2", "1", `{NoAI:1b,NoGravity:1b,Passengers:[{id:"minecraft:piglin_brute",NoAI:1b,IsImmuneToZombification:1b,TimeInOverworld:218}]}`})
	check := func(s *Server) {
		t.Helper()
		riders := 0
		for _, m := range s.entities.All() {
			if m.Type != mustEntityType("piglin_brute") {
				continue
			}
			if m.Riding == 0 || !m.ImmuneToZombification || m.TimeInOverworld != 218 || m.ExtraNBT["TimeInOverworld"] != nil || m.ExtraNBT["IsImmuneToZombification"] != nil {
				t.Fatalf("bad rider vehicle %d, immune %t, elapsed %d, extras %v", m.Riding, m.ImmuneToZombification, m.TimeInOverworld, m.ExtraNBT)
			}
			riders++
		}
		if riders != 1 {
			t.Fatalf("got %d brute passengers", riders)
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
