package server

import "testing"

func TestCraftingTableTickReacquisition(t *testing.T) {
	s := simulationTestServer(t)
	q, _ := outboundPipe(t, s, false)
	const criterion = "unlock_right_away"
	criteria, reqs := q.advCriteriaReqs(advCraftingTable)
	m := &advMeta{id: advCraftingTable, criteria: criteria, reqs: reqs}
	q.pendingAdv = map[string]savedAdv{advCraftingTable: {Done: true, Criteria: map[string]int64{criterion: 7}}}
	if !q.initAdvancements(10) {
		t.Fatal("missing saved progress")
	}
	check := func(at int64, count int) {
		t.Helper()
		if err := s.flushAdvancements(q); err != nil {
			t.Fatal(err)
		}
		got := q.advCrits[advCraftingTable][criterion]
		if !q.advCraftAcquired || !q.advDone[advCraftingTable] || got <= 0 || at > 0 && got != at {
			t.Fatalf("tick criterion timestamp=%d want %d obtained=%v", got, at, q.advCraftAcquired)
		}
		packets := readPumpQueue(t, q)
		if len(packets) != count || count > 0 && packets[0].ID != q.ids().PlayUpdateAdvance {
			t.Fatalf("expected %d progress updates, got %d packets", count, len(packets))
		}
	}
	check(7, 1)
	check(7, 0)
	if !s.revokeGameCriterion(q, m, criterion) || q.advCraftAcquired || q.advDone[advCraftingTable] {
		t.Fatal("revoke retained startup completion")
	}
	check(0, 1)
	at := q.advCrits[advCraftingTable][criterion]
	if at <= 10 {
		t.Fatal("reacquisition restored the old timestamp")
	}
	check(at, 0)
	if s.revokeAdvancement(q, m) != 1 || q.advCraftAcquired {
		t.Fatal("whole advancement revoke retained startup completion")
	}
	check(0, 1)
	q.initAdvancements(21)
	check(21, 0)
}

func TestCraftingTableTickPackOverrides(t *testing.T) {
	for _, override := range []string{advCraftingTable, advRecipesRoot} {
		s := simulationTestServer(t)
		s.advancementPack = &advancementRegistry{entries: gameAdvs, custom: map[string]bool{override: true}}
		q, _ := outboundPipe(t, s, false)
		q.initAdvancements(11)
		if q.advCraftAcquired {
			t.Fatalf("premature acquisition for %s", override)
		}
		if err := s.flushAdvancements(q); err != nil {
			t.Fatal(err)
		}
		_, got := q.advCrits[advCraftingTable]["unlock_right_away"]
		if want := override == advRecipesRoot; got != want || q.advCraftAcquired != want || q.advDone[advCraftingTable] != want {
			t.Fatalf("override=%s acquired=%v done=%v want %v", override, got, q.advDone[advCraftingTable], want)
		}
		if packets := readPumpQueue(t, q); len(packets) != 1 || packets[0].ID != q.ids().PlayUpdateAdvance {
			t.Fatal("missing startup reset")
		}
	}
}

func BenchmarkCompletedCraftingTick(b *testing.B) {
	s := &Server{}
	for _, force := range []bool{true, false} {
		name := "acquired"
		if force {
			name = "lookup"
		}
		b.Run(name, func(b *testing.B) {
			players := make([]Session, 1000)
			for i := range players {
				players[i].server = s
				players[i].initAdvancements(10)
			}
			b.ReportAllocs()
			for b.Loop() {
				for i := range players {
					q := &players[i]
					if force {
						q.advCraftAcquired = false
					}
					if err := s.flushAdvancements(q); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
