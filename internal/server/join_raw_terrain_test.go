package server

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mc-go/internal/world"
	"mc-go/internal/worldgen"
)

func newJoinRawTerrainFixture(t *testing.T) (*Server, *dimension, *joinPreparationJob, *joinRawTerrainWork) {
	t.Helper()
	s := joinPrepTestServer(t, nil)
	d := s.dims[dimOverworld]
	d.w.Stop()
	d.minY, d.height = -64, 384
	source, err := newTerrainSource(12345, nil, "overworld", "overworld", d.minY, d.height, false)
	if err != nil {
		t.Fatal(err)
	}
	d.terrain = source
	d.w = world.NewProvided(s.bus, 8, source)
	s.world = d.w
	s.setWorldSpawn(0, 162, 0)
	sess := joinPrepTestSession(t, s, "DetachedTerrain")
	job := &joinPreparationJob{
		session: sess,
		plan:    buildJoinPreparationPlan(joinPrepTestTarget(t, s, sess)),
	}
	var work *joinRawTerrainWork
	s.simulationAction(func() {
		var step joinPreparationStep
		var complete bool
		var err error
		step, complete, err, work = s.joinPreparationTurnOwned(job, true)
		if err != nil || complete || step != joinPreparationNone || job.factIndex != 0 ||
			work == nil || work.key != [2]int{0, 0} || len(work.keys) != 25 {
			t.Fatalf("first turn step=%d complete=%v index=%d work=%v err=%v", step, complete, job.factIndex, work != nil, err)
		}
	})
	return s, d, job, work
}

func gateJoinRawTerrain(t *testing.T, work *joinRawTerrainWork, job *joinPreparationJob, terrain func(int32, int32) *worldgen.ProtoChunk) (<-chan []*worldgen.ProtoChunk, func()) {
	t.Helper()
	started := make(chan [2]int32, len(work.keys))
	release := make(chan struct{})
	var releaseOnce sync.Once
	open := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(open)

	result := make(chan []*worldgen.ProtoChunk, 1)
	go func() {
		result <- generateRawTerrain(work.keys, 2, &job.canceled, func(cx, cz int32) *worldgen.ProtoChunk {
			started <- [2]int32{cx, cz}
			<-release
			return terrain(cx, cz)
		})
	}()

	var first [2]int32
	for i := range 2 {
		select {
		case key := <-started:
			if i > 0 && key == first {
				t.Fatal("two raw workers started the same coordinate")
			}
			first = key
		case <-time.After(5 * time.Second):
			t.Fatal("two distinct raw workers did not start before release")
		}
	}
	return result, open
}

func TestJoinRawTerrainDetachedOwnerHandoff(t *testing.T) {
	s, d, job, work := newJoinRawTerrainFixture(t)
	result, release := gateJoinRawTerrain(t, work, job, work.batch.Terrain)

	beforeDir := t.TempDir()
	edit := world.Pos{X: 1, Y: 319, Z: 1}
	applied := world.BlockStateMust("gold_block")
	var before *world.DimensionSaveSnapshot
	ownerDone := make(chan struct{})
	go func() {
		s.simulationAction(func() {
			if d.w.PeekBaseChunk(0, 0) != nil || job.session.state.Load() != StateConfiguration || len(job.session.sendCh) != 0 {
				t.Error("detached work published a base chunk or Play data")
			}
			before = d.w.CaptureDimensionSave(d.minY, d.height, nil, nil)
			d.w.SetBlock(edit, applied)
		})
		close(ownerDone)
	}()
	joinPrepTestWait(t, ownerDone, "save capture and edit during raw generation")
	release()

	var raw []*worldgen.ProtoChunk
	select {
	case raw = <-result:
	case <-time.After(30 * time.Second):
		t.Fatal("raw terrain batch did not finish")
	}
	for _, column := range raw {
		if column == nil {
			t.Fatal("raw terrain batch left a column incomplete")
		}
	}
	var after *world.DimensionSaveSnapshot
	s.simulationAction(func() {
		if complete, err := s.finishJoinRawTerrainOwned(job, work, raw); complete || err != nil {
			t.Fatalf("owned handoff complete=%v err=%v", complete, err)
		}
		base := d.w.PeekBaseChunk(0, 0)
		if job.factIndex != 1 || base == nil || !s.joinColumnFactsWarmOwned(d, work.key) {
			t.Fatal("owned handoff did not complete exactly one facts column")
		}
		if base.At(edit.X, edit.Y, edit.Z) == applied || d.w.GetBlock(edit) != applied {
			t.Fatal("owned handoff replaced or ignored the live edit")
		}
		if job.session.state.Load() != StateConfiguration || len(job.session.sendCh) != 0 {
			t.Fatal("a raw facts unit published Play admission")
		}
		after = d.w.CaptureDimensionSave(d.minY, d.height, nil, nil)
	})
	afterDir := t.TempDir()
	if err := before.Write(beforeDir, dimOverworld); err != nil {
		t.Fatal(err)
	}
	if err := after.Write(afterDir, dimOverworld); err != nil {
		t.Fatal(err)
	}
	region := filepath.Join("region", "r.0.0.mca")
	if _, err := os.Stat(filepath.Join(world.DimensionDir(beforeDir, dimOverworld), region)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("save captured before owned handoff created a region: %v", err)
	}
	rows, err := world.ReadRegionFile(filepath.Join(world.DimensionDir(afterDir, dimOverworld), region))
	if err != nil || rows[[2]int32{0, 0}] == nil {
		t.Fatalf("owned handoff was absent from subsequent save: %v", err)
	}
}

func TestJoinRawTerrainCanceledBatchCannotPublish(t *testing.T) {
	s, d, job, work := newJoinRawTerrainFixture(t)
	result, release := gateJoinRawTerrain(t, work, job, func(cx, cz int32) *worldgen.ProtoChunk {
		return &worldgen.ProtoChunk{CX: cx, CZ: cz}
	})
	job.canceled.Store(true)
	release()
	var raw []*worldgen.ProtoChunk
	select {
	case raw = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("canceled raw terrain workers did not join")
	}
	var finished int
	for _, column := range raw {
		if column != nil {
			finished++
		}
	}
	if finished != 2 {
		t.Fatalf("canceled batch completed %d raw columns, want only the two already running", finished)
	}
	s.simulationAction(func() {
		if complete, err := s.finishJoinRawTerrainOwned(job, work, raw); !complete || !errors.Is(err, net.ErrClosed) {
			t.Fatalf("canceled owned handoff complete=%v err=%v", complete, err)
		}
		if len(work.source.terr) != 0 || d.w.PeekBaseChunk(0, 0) != nil || job.factIndex != 0 {
			t.Fatal("canceled raw terrain published state")
		}
	})
}
