package server

import (
	"errors"
	"net"
	"testing"
	"time"

	"mc-go/internal/world"
	"mc-go/internal/worldgen"
)

func newJoinLightRawTerrainFixture(t *testing.T) (*Server, *dimension, *joinPreparationJob, *joinRawTerrainWork) {
	t.Helper()
	s, d, job, _ := newJoinRawTerrainFixture(t)
	var work *joinRawTerrainWork
	s.simulationAction(func() {
		job.factIndex = len(job.plan.facts)
		var step joinPreparationStep
		var complete bool
		var err error
		step, complete, err, work = s.joinPreparationTurnOwned(job, true)
		light := job.plan.light[0]
		first := [2]int{light[0] - 1, light[1] - 1}
		if err != nil || complete || step != joinPreparationNone || job.lightIndex != 0 ||
			work == nil || work.phase != joinPreparationLight || work.index != 0 ||
			work.key != first || len(work.keys) != 25 {
			t.Fatalf("light turn step=%d complete=%v index=%d work=%v err=%v", step, complete, job.lightIndex, work != nil, err)
		}
	})
	return s, d, job, work
}

func TestJoinRawTerrainLightDetachedOwnerHandoff(t *testing.T) {
	s, d, job, work := newJoinLightRawTerrainFixture(t)
	result, release := gateJoinRawTerrain(t, work, job, work.batch.Terrain)
	key := job.plan.light[0]
	edit := world.Pos{X: work.key[0]*16 + 2, Y: 319, Z: work.key[1]*16 + 2}
	applied := world.BlockStateMust("gold_block")
	ownerDone := make(chan struct{})
	go func() {
		s.simulationAction(func() {
			if d.skyGen[key] || d.nonEmptyCnt[work.key] != nil ||
				d.w.PeekBaseChunk(work.key[0], work.key[1]) != nil || len(work.source.terr) != 0 {
				t.Error("detached light precursor published state")
			}
			d.w.SetBlock(edit, applied)
		})
		close(ownerDone)
	}()
	joinPrepTestWait(t, ownerDone, "owner edit during detached light terrain generation")
	release()

	var raw []*worldgen.ProtoChunk
	select {
	case raw = <-result:
	case <-time.After(30 * time.Second):
		t.Fatal("detached light terrain did not finish")
	}
	s.simulationAction(func() {
		if complete, err := s.finishJoinRawTerrainOwned(job, work, raw); complete || err != nil {
			t.Fatalf("light handoff complete=%v err=%v", complete, err)
		}
		if job.lightIndex != 1 || len(d.skyGen) != 1 || !d.skyGen[key] || d.nonEmptyCnt[work.key] == nil {
			t.Fatal("handoff did not complete exactly one light unit")
		}
		base := d.w.PeekBaseChunk(work.key[0], work.key[1])
		if base == nil || base.At(edit.X&15, edit.Y, edit.Z&15) == applied || d.w.GetBlock(edit) != applied {
			t.Fatal("owned light preparation replaced or ignored the live edit")
		}
		sec := (edit.Y - d.minY) >> 4
		wantCount := 0
		for _, block := range base.Sections[sec] {
			if block != world.Air {
				wantCount++
			}
		}
		if base.At(edit.X&15, edit.Y, edit.Z&15) == world.Air {
			wantCount++
		}
		if got := d.nonEmptyCnt[work.key][sec]; got != wantCount {
			t.Fatalf("light eligibility count = %d, want %d including the live override", got, wantCount)
		}
		if job.session.state.Load() != StateConfiguration || len(job.session.sendCh) != 0 {
			t.Fatal("light preparation published Play admission")
		}
	})
}

func TestJoinRawTerrainLightCanceledBatchCannotPublish(t *testing.T) {
	s, d, job, work := newJoinLightRawTerrainFixture(t)
	key := job.plan.light[0]
	result, release := gateJoinRawTerrain(t, work, job, func(cx, cz int32) *worldgen.ProtoChunk {
		return &worldgen.ProtoChunk{CX: cx, CZ: cz}
	})
	job.cancel()
	release()

	var raw []*worldgen.ProtoChunk
	select {
	case raw = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("canceled light terrain workers did not join")
	}
	s.simulationAction(func() {
		if complete, err := s.finishJoinRawTerrainOwned(job, work, raw); !complete || !errors.Is(err, net.ErrClosed) {
			t.Fatalf("canceled light handoff complete=%v err=%v", complete, err)
		}
		if job.lightIndex != 0 || d.skyGen[key] || d.nonEmptyCnt[work.key] != nil ||
			d.w.PeekBaseChunk(work.key[0], work.key[1]) != nil || len(work.source.terr) != 0 {
			t.Fatal("canceled light terrain published state")
		}
	})
}

func TestJoinRawTerrainLightRevalidatesPlanAndWarmCache(t *testing.T) {
	s, d, job, work := newJoinLightRawTerrainFixture(t)
	key := job.plan.light[0]
	raw := make([]*worldgen.ProtoChunk, len(work.keys))
	for i, coordinate := range work.keys {
		raw[i] = &worldgen.ProtoChunk{CX: coordinate[0], CZ: coordinate[1]}
	}

	s.simulationAction(func() {
		job.lightIndex = 1
		if complete, err := s.finishJoinRawTerrainOwned(job, work, raw); complete || err != nil ||
			job.lightIndex != 1 || len(work.source.terr) != 0 || len(d.skyGen) != 0 {
			t.Fatal("stale work published into another light index")
		}
		job.lightIndex = 0
		job.factIndex--
		if complete, err := s.finishJoinRawTerrainOwned(job, work, raw); complete || err != nil ||
			job.lightIndex != 0 || len(work.source.terr) != 0 || len(d.skyGen) != 0 {
			t.Fatal("light work published before facts completed")
		}
		job.factIndex++
		d.lightMu.Lock()
		d.skyGen = map[[2]int]bool{key: true}
		d.lightMu.Unlock()
		if complete, err := s.finishJoinRawTerrainOwned(job, work, raw); complete || err != nil ||
			job.lightIndex != 1 || len(work.source.terr) != 0 || !d.skyGen[key] {
			t.Fatal("light handoff changed a unit that became warm")
		}
	})
}
