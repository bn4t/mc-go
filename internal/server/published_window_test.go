package server

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"mc-go/internal/world"
)

func TestPublishedWindowRetainsPacingAndOrder(t *testing.T) {
	s := joinPrepTestServer(t, func(world.Pos) world.Block { return world.Air })
	q := livePrepSession(t, s, "RepeatView")
	j := livePrepRequest(t, s, q, 20, 20)
	joinPrepTestWait(t, j.done, "completed view")
	if j.err != nil {
		t.Fatal(j.err)
	}
	s.simulationAction(func() {
		generation := q.liveGeneration
		order := slices.Clone(q.pending)
		queued := maps.Clone(q.queued)
		if len(order) != 49 || len(queued) != 49 || len(q.sent) != 0 {
			t.Fatal("incomplete initial view")
		}
		repeat := func() {
			t.Helper()
			if err := s.sendWindow(q, 20, 20); err != nil {
				t.Fatal(err)
			}
			if q.livePreparation != nil || q.liveGeneration != generation || !maps.Equal(q.queued, queued) {
				t.Fatal("unchanged view changed target or tracking")
			}
		}
		repeat()
		if len(q.sendCh) != 0 || !slices.Equal(order, q.pending) {
			t.Fatal("unfunded movement spent credit or reordered the queue")
		}
		q.rate, q.burst, q.interval, q.cool = 2, 1, 1, 0
		repeat()
		repeat()
		if q.burst != 0 || len(q.sent) != 2 || !q.sent[order[0]] || !q.sent[order[1]] || !slices.Equal(order[2:], q.pending) {
			t.Fatal("movement spent the wrong credit or changed delivery order")
		}
		q.resetChunks()
		if q.liveTargetSet || q.liveGeneration == generation || len(q.sent) != 0 || len(q.queued) != 0 {
			t.Fatal("reset retained a published target")
		}
	})
	packets := readPumpQueue(t, q)
	assertPumpBatch(t, packets, 2)
	if len(packets) != 4 {
		t.Fatalf("got %d packets for a single two-column batch", len(packets))
	}
	replacement := livePrepRequest(t, s, q, 20, 20)
	joinPrepTestWait(t, replacement.done, "replacement view")
	if replacement.err != nil {
		t.Fatal(replacement.err)
	}
	s.simulationAction(func() {
		if !q.liveTargetSet || len(q.pending) != 49 || len(q.sent) != 0 || len(q.queued) != 49 {
			t.Fatal("reset did not require a fresh, unfunded publication")
		}
	})
}

func BenchmarkPublishedWindow(b *testing.B) {
	for _, radius := range []int{2, 10, 32} {
		for _, prune := range []bool{true, false} {
			b.Run(fmt.Sprintf("radius%d/prune%t", radius, prune), func(b *testing.B) {
				d := &dimension{name: dimOverworld}
				s := &Server{}
				q := &Session{opened: true}
				q.dim.Store(d)
				q.spawned.Store(true)
				target := joinPreparationTarget{dimension: d, cx: -4, cz: 2, radius: radius, incarnation: q.ID()}
				q.liveTarget, q.liveTargetSet = target, true
				q.queued = make(map[[2]int]bool)
				for _, k := range buildLivePreparationPlan(q, target, false).facts {
					q.queued[k] = true
				}
				if len(q.queued) == 0 {
					b.Fatal("empty view")
				}
				b.ReportAllocs()
				for b.Loop() {
					var err error
					if prune {
						err = s.finishWindowOwned(q, target.cx, target.cz, radius, nil)
					} else {
						err = s.stageLiveWindowOwned(q, target.cx, target.cz, radius, false)
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
