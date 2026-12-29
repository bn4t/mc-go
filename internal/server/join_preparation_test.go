package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mc-go/api/player"
	"mc-go/api/worldview"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func joinPrepTestServer(t *testing.T, gen func(world.Pos) world.Block) *Server {
	t.Helper()
	s := New("unused")
	s.MaxPlayers, s.ViewDistance = 128, 2
	s.SetFrozen(true)
	d := s.dims[dimOverworld]
	d.w.Stop()
	d.w = world.NewGen(nil, 8, gen)
	s.world = d.w
	d.minY, d.height = -16, 32
	s.setWorldSpawn(0, 1, 0)
	t.Cleanup(s.Stop)
	return s
}

func joinPrepTestSession(t *testing.T, s *Server, name string) *Session {
	t.Helper()
	sess, _ := outboundPipe(t, s, false)
	sess.playerRecord.java, sess.playerRecord.core = sess, s
	sess.setIdentity(name, offlineUUID(name))
	sess.teleportNext.Store(1)
	sess.teleportAck.Store(-1)
	sess.state.Store(StateConfiguration)
	s.simulationAction(func() {
		if err := s.reservePlayerOwned(context.Background(), &sess.playerRecord); err != nil {
			t.Fatal(err)
		}
	})
	return sess
}

func joinPrepTestTarget(t *testing.T, s *Server, sess *Session) joinPreparationTarget {
	t.Helper()
	var target joinPreparationTarget
	s.simulationAction(func() {
		var ok bool
		target, ok = s.joinPreparationTargetOwned(sess)
		if !ok {
			t.Fatal("valid configuring session has no preparation target")
		}
	})
	return target
}

func joinPrepTestWait(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not finish", what)
	}
}

func TestJoinPreparationPlanGeometryAndOrder(t *testing.T) {
	for _, skylight := range []bool{true, false} {
		target := joinPreparationTarget{cx: -7, cz: 4, radius: 2, skylight: skylight}
		plan := buildJoinPreparationPlan(target)
		if len(plan.facts) != 49 {
			t.Fatalf("radius two facts=%d, want 49", len(plan.facts))
		}
		first := [][2]int{{-7, 4}, {-8, 4}, {-7, 3}, {-7, 5}, {-6, 4}}
		if !reflect.DeepEqual(plan.facts[:len(first)], first) {
			t.Fatalf("nearest-first prefix=%v, want %v", plan.facts[:len(first)], first)
		}
		seen := map[[2]int]bool{}
		for _, key := range plan.facts {
			if seen[key] || key[0] < -10 || key[0] > -4 || key[1] < 1 || key[1] > 7 {
				t.Fatalf("duplicate or outside radius-two square: %v", key)
			}
			seen[key] = true
		}
		if !skylight {
			if len(plan.light) != 0 {
				t.Fatal("skyless plan includes light generation")
			}
			continue
		}
		if len(plan.light) != 121 || plan.light[0] != [2]int{-9, 2} || plan.light[24] != [2]int{-5, 6} {
			t.Fatalf("radius-two halo count/order=%d/%v", len(plan.light), plan.light[:25])
		}
		seen = map[[2]int]bool{}
		for _, key := range plan.light {
			if seen[key] || key[0] < -12 || key[0] > -2 || key[1] < -1 || key[1] > 9 {
				t.Fatalf("duplicate or outside eleven-column halo: %v", key)
			}
			seen[key] = true
		}
	}
	for _, radius := range []int{0, 33} {
		plan := buildJoinPreparationPlan(joinPreparationTarget{radius: radius, skylight: true})
		if len(plan.facts) != 0 || len(plan.light) != 0 {
			t.Fatalf("invalid radius %d allocated a plan", radius)
		}
	}
}

func TestJoinPreparationOpeningBatch(t *testing.T) {
	target := joinPreparationTarget{cx: -7, cz: 4, radius: 4, skylight: true}
	full := buildJoinPreparationPlan(target)
	target.openingLightOnly = true
	opening := buildJoinPreparationPlan(target)
	if !reflect.DeepEqual(opening.facts, full.facts) {
		t.Fatal("opening light preparation changed the terrain preparation order")
	}
	wantLight := make(map[[2]int]bool)
	for _, column := range opening.facts[:9] {
		for dx := -2; dx <= 2; dx++ {
			for dz := -2; dz <= 2; dz++ {
				wantLight[[2]int{column[0] + dx, column[1] + dz}] = true
			}
		}
	}
	for _, column := range opening.light {
		if !wantLight[column] {
			t.Fatalf("unexpected or repeated opening light column %v", column)
		}
		delete(wantLight, column)
	}
	if len(wantLight) != 0 {
		t.Fatalf("missing opening light columns %v", wantLight)
	}
}

func TestConfigurationJoinPreparesWithoutTakingPlaySlot(t *testing.T) {
	s := joinPrepTestServer(t, func(world.Pos) world.Block { return world.Air })
	sess, _ := outboundPipe(t, s, false)
	sess.pr = protocol.NewReader(sess.conn)
	sess.playerRecord.java, sess.playerRecord.core = sess, s
	sess.setIdentity("ColdConfigure", offlineUUID("ColdConfigure"))
	sess.state.Store(StateLogin)
	d := s.dims[dimOverworld]
	s.simulationAction(func() {
		d.terrain = &terrainSource{}
		if err := s.reservePlayerOwned(t.Context(), &sess.playerRecord); err != nil {
			t.Fatal(err)
		}
		sess.state.Store(StateConfiguration)
	})
	t.Cleanup(func() {
		s.simulationAction(func() { d.terrain = nil })
	})

	keepAlive := newConfigurationKeepAlive(s, time.Now())
	if !s.prepareConfigurationJoin(sess, &keepAlive) {
		t.Fatal("cold Configuration preparation failed")
	}
	s.simulationAction(func() {
		if !d.skyGen[[2]int{0, 0}] {
			t.Fatal("opening column was not prepared during Configuration")
		}
		if sess.hasSlot || s.javaAdmissionCount(ProtocolVersion) != 0 ||
			sess.state.Load() != StateConfiguration || len(s.statusPlayers) != 0 {
			t.Fatal("preparation admitted the session to Play")
		}
	})
}

func TestJoinPreparationTargetUsesFinalRestoreRulesWithoutPublishing(t *testing.T) {
	s := joinPrepTestServer(t, func(world.Pos) world.Block { return world.Air })
	sess := joinPrepTestSession(t, s, "PrepTarget")
	initial := joinPrepTestTarget(t, s, sess)
	if initial.dimension != s.dims[dimOverworld] || initial.cx != 0 || initial.cz != 0 || initial.radius != 2 {
		t.Fatalf("initial target=%+v", initial)
	}
	s.simulationAction(func() { s.setWorldSpawn(320, 1, -160) })
	changed := joinPrepTestTarget(t, s, sess)
	if changed == initial || changed.cx != 20 || changed.cz != -10 {
		t.Fatalf("changed world spawn target=%+v", changed)
	}
	s.savedPlayersMu.Lock()
	s.savedPlayers = map[string]playerPersist{
		DashUUID(sess.getUUID()): {Dim: dimNether, X: 112, Y: 65, Z: 96},
		sess.getName():           {Dim: dimEnd, X: -16.5, Y: 0, Z: -0.5, PositionSaved: true},
	}
	s.savedPlayersMu.Unlock()
	saved := joinPrepTestTarget(t, s, sess)
	// The 26.2 end dimension type has skylight.
	if saved.dimension != s.dims[dimEnd] || saved.cx != -2 || saved.cz != -1 || !saved.skylight {
		t.Fatalf("name-keyed restore target=%+v", saved)
	}
	s.savedPlayersMu.Lock()
	delete(s.savedPlayers, sess.getName())
	s.savedPlayersMu.Unlock()
	fallback := joinPrepTestTarget(t, s, sess)
	if fallback.dimension != s.dims[dimNether] || fallback.cx != 7 || fallback.cz != 6 {
		t.Fatalf("UUID-keyed restore target=%+v", fallback)
	}
	for _, invalid := range []playerPersist{{Dim: "unknown", X: 999, Y: 75}, {Dim: dimEnd, X: 999, Y: 0}} {
		s.savedPlayersMu.Lock()
		s.savedPlayers[sess.getName()] = invalid
		s.savedPlayersMu.Unlock()
		if got := joinPrepTestTarget(t, s, sess); got != changed {
			t.Fatalf("invalid saved destination changed target: %+v", got)
		}
	}
	if sess.state.Load() != StateConfiguration || sess.entityID.Load() != 0 || sess.active.Load() || sess.admitted || sess.spawned.Load() || len(sess.sendCh) != 0 {
		t.Fatal("target resolution published session state or packets")
	}
}

func TestJoinPreparationStepHasOneColdUnitAndBoundedWarmSkips(t *testing.T) {
	s := joinPrepTestServer(t, func(world.Pos) world.Block { return world.Air })
	sess := joinPrepTestSession(t, s, "PrepStep")
	target := joinPrepTestTarget(t, s, sess)
	job := &joinPreparationJob{session: sess, plan: buildJoinPreparationPlan(target)}
	d := target.dimension
	s.simulationAction(func() {
		kind, complete, err := s.stepJoinPreparationOwned(job)
		if kind != joinPreparationFacts || complete || err != nil || job.factIndex != 1 || len(d.skyTops) != 1 || len(d.nonEmptyCnt) != 1 || len(d.skyGen) != 0 {
			t.Fatalf("first unit kind=%d complete=%v error=%v cursor=%d tops=%d counts=%d generated=%d", kind, complete, err, job.factIndex, len(d.skyTops), len(d.nonEmptyCnt), len(d.skyGen))
		}
	})
	// A whole plan that is already warm must still release ownership after
	// at most 64 checks. This pins the overlapping-join fast path's bound.
	large := target
	large.radius = 8
	job = &joinPreparationJob{session: sess, plan: buildJoinPreparationPlan(large)}
	s.simulationAction(func() {
		for _, key := range job.plan.facts {
			d.nonEmptyCnt[key] = map[int]int{}
			d.skyTops[key] = &[256]int32{}
			for sec := 0; sec < d.sections(); sec++ {
				s.cacheSectionFlags(d, randSectionKey{dim: d.name, x: key[0], y: sec, z: key[1]}, 0)
			}
		}
		d.skyGen = map[[2]int]bool{}
		for _, key := range job.plan.light {
			d.skyGen[key] = true
		}
		kind, complete, err := s.stepJoinPreparationOwned(job)
		if kind != joinPreparationNone || complete || err != nil || job.factIndex+job.lightIndex != maxJoinPreparationSkips {
			t.Fatalf("warm unit kind=%d complete=%v error=%v cursors=%d/%d", kind, complete, err, job.factIndex, job.lightIndex)
		}
		turns := 1
		for !complete {
			before := job.factIndex + job.lightIndex
			kind, complete, err = s.stepJoinPreparationOwned(job)
			if kind != joinPreparationNone || err != nil || job.factIndex+job.lightIndex-before > maxJoinPreparationSkips {
				t.Fatal("warm plan exceeded its bounded check count")
			}
			turns++
		}
		if turns < 2 {
			t.Fatal("large warm plan completed in one owner turn")
		}
	})
}

func TestJoinPreparationSchedulerFrozenBoundaryCommitsEdit(t *testing.T) {
	var s *Server
	var sess *Session
	var once sync.Once
	var armed atomic.Bool
	var job *joinPreparationJob
	observation := make(chan error, 1)
	pos := world.Pos{X: 1, Y: 0, Z: 1}
	stone, _ := world.BlockCatalog().State(world.Stone)
	s = joinPrepTestServer(t, func(world.Pos) world.Block {
		if !armed.Load() {
			return world.Air
		}
		once.Do(func() {
			if !s.queueSimulationAction(func() {
				if sess.state.Load() != StateConfiguration || sess.entityID.Load() != 0 || sess.active.Load() || sess.admitted || sess.spawned.Load() || len(sess.sendCh) != 0 {
					observation <- errors.New("first preparation boundary exposed a partial join")
					return
				}
				d := s.dims[dimOverworld]
				if len(d.skyTops) != 1 || len(d.skyGen) != 0 {
					observation <- fmt.Errorf("first boundary completed more than one unit: tops=%d generated=%d", len(d.skyTops), len(d.skyGen))
					return
				}
				select {
				case <-job.done:
					observation <- errors.New("observer action ran after preparation finished")
					return
				default:
				}
				result, err := s.editBlockOwned(context.Background(), worldview.Edit{Dimension: dimOverworld, Position: worldview.Pos{X: int32(pos.X), Y: int32(pos.Y), Z: int32(pos.Z)}, State: stone}, "test")
				if err != nil || !result.Applied {
					observation <- fmt.Errorf("edit at preparation boundary applied=%v error=%v", result.Applied, err)
					return
				}
				observation <- nil
			}) {
				observation <- errors.New("could not queue boundary edit")
			}
		})
		return world.Air
	})
	sess = joinPrepTestSession(t, s, "PrepBoundary")
	view, _ := watchTestVolume(t, s, worldview.Request{Dimension: dimOverworld, Bounds: worldview.Box{Min: worldview.Pos{X: 1, Y: 0, Z: 1}, Max: worldview.Pos{X: 2, Y: 1, Z: 2}}})
	target := joinPrepTestTarget(t, s, sess)
	p := newJoinPreparationScheduler(s, 1)
	t.Cleanup(p.close)
	var ok bool
	job, ok = p.reserve(sess)
	armed.Store(true)
	if !ok || !p.submit(job, buildJoinPreparationPlan(target)) {
		t.Fatal("could not submit preparation")
	}
	joinPrepTestWait(t, job.done, "frozen preparation")
	if job.err != nil {
		t.Fatal(job.err)
	}
	select {
	case err := <-observation:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("preparation never reached the deferred owner boundary")
	}
	if s.TickCount() != 0 || !s.clock.isFrozen() {
		t.Fatal("preparation depended on advancing the game clock")
	}
	if got := s.world.GetBlock(pos); got != world.Stone {
		t.Fatalf("boundary edit disappeared: state=%d", got)
	}
	update := nextTestWorldUpdate(t, view)
	if update.Kind != worldview.Delta || len(update.Changes) != 1 || update.Changes[0].State != world.Stone {
		t.Fatalf("boundary edit was not committed to the existing block observer: %+v", update)
	}
	s.simulationAction(func() {
		mapping, _ := world.BlockMapping(776)
		body, err := encodeChunkSnapshot(captureChunkSnapshot(target.dimension, target.cx, target.cz, nil, mapping))
		if err != nil {
			t.Fatal(err)
		}
		wire, _ := mapping.Lookup(world.Stone)
		if got := chunkSnapshotStateAt(t, body, pos.X, pos.Y, pos.Z, target.dimension.minY); got != wire {
			t.Fatalf("final captured chunk state=%d, want edited state=%d", got, wire)
		}
	})
}

func TestJoinPreparationQueuedCancellationAndRunningRetention(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once, releaseOnce sync.Once
	s := joinPrepTestServer(t, func(world.Pos) world.Block {
		once.Do(func() { close(started); <-release })
		return world.Air
	})
	sessions := []*Session{joinPrepTestSession(t, s, "PrepRunning"), joinPrepTestSession(t, s, "PrepQueued"), joinPrepTestSession(t, s, "PrepSpare")}
	plans := make([]joinPreparationPlan, len(sessions))
	for i, sess := range sessions {
		plans[i] = buildJoinPreparationPlan(joinPrepTestTarget(t, s, sess))
	}
	p := newJoinPreparationScheduler(s, 2)
	t.Cleanup(p.close)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	first, ok := p.reserve(sessions[0])
	if !ok || !p.submit(first, plans[0]) {
		t.Fatal("running job was rejected")
	}
	joinPrepTestWait(t, started, "blocked first unit")
	var previous *joinPreparationJob
	for i := 0; i < 80; i++ {
		queued, accepted := p.reserve(sessions[1])
		if !accepted || !p.submit(queued, plans[1]) {
			t.Fatalf("queued reservation %d rejected", i)
		}
		if previous != nil {
			previous.cancel()
			p.mu.Lock()
			current := p.bySession[sessions[1]]
			p.mu.Unlock()
			if current != queued {
				t.Fatal("old receipt cancellation retired its session's successor")
			}
		}
		if _, duplicate := p.reserve(sessions[1]); duplicate || p.submit(queued, plans[1]) {
			t.Fatal("duplicate session or duplicate submission was accepted")
		}
		overflow, accepted := p.reserve(sessions[2])
		if !accepted || !p.submit(overflow, joinPreparationPlan{target: plans[2].target}) {
			t.Fatal("full scheduler refused a waiting job")
		}
		p.mu.Lock()
		active, waiting, planned := p.active, len(p.waiting), overflow.plan.facts != nil
		p.mu.Unlock()
		if active != 2 || waiting != 1 || planned {
			t.Fatalf("overflow active=%d waiting=%d planned=%v", active, waiting, planned)
		}
		overflow.cancel()
		joinPrepTestWait(t, overflow.done, "waiting cancellation")
		queued.cancel()
		joinPrepTestWait(t, queued.done, "queued cancellation")
		if !errors.Is(queued.err, net.ErrClosed) {
			t.Fatalf("queued cancellation error=%v", queued.err)
		}
		p.mu.Lock()
		retained, queuedCount := len(p.jobs), len(p.queue)
		p.mu.Unlock()
		if retained != 1 || queuedCount != 0 {
			t.Fatalf("canceled plans retained: jobs=%d queue=%d", retained, queuedCount)
		}
		previous = queued
	}
	spare, ok := p.reserve(sessions[2])
	if !ok || !p.submit(spare, plans[2]) {
		t.Fatal("canceled queued job did not release capacity")
	}
	first.cancel()
	select {
	case <-first.done:
		t.Fatal("running cancellation released its slot before the unit ended")
	default:
	}
	last, ok := p.reserve(sessions[1])
	if !ok || !p.submit(last, plans[1]) {
		t.Fatal("waiting job was refused")
	}
	p.mu.Lock()
	active, waiting := p.active, len(p.waiting)
	p.mu.Unlock()
	if active != 2 || waiting != 1 {
		t.Fatalf("running canceled work did not retain its slot: active=%d waiting=%d", active, waiting)
	}
	releaseOnce.Do(func() { close(release) })
	joinPrepTestWait(t, first.done, "running cancellation retirement")
	if !errors.Is(first.err, net.ErrClosed) {
		t.Fatalf("running cancellation error=%v", first.err)
	}
	joinPrepTestWait(t, spare.done, "remaining active job")
	joinPrepTestWait(t, last.done, "promoted waiting job")
	if spare.err != nil || last.err != nil {
		t.Fatalf("promoted completion errors: spare=%v last=%v", spare.err, last.err)
	}
	p.mu.Lock()
	jobs := len(p.jobs)
	active, waiting = p.active, len(p.waiting)
	p.mu.Unlock()
	if jobs != 0 || active != 0 || waiting != 0 {
		t.Fatalf("finished scheduler retained jobs=%d active=%d waiting=%d", jobs, active, waiting)
	}
}

// More simultaneous joins and window changes than active slots must all finish.
func TestJoinPreparationBurstBeyondActiveSlotsCompletes(t *testing.T) {
	const burst = maxJoinPreparationJobs*2 + 7
	s := joinPrepTestServer(t, func(world.Pos) world.Block { return world.Air })
	s.MaxPlayers = 2 * burst
	live := make([]*Session, burst)
	for i := range live {
		live[i] = livePrepSession(t, s, fmt.Sprintf("LiveBurst%d", i))
	}
	receipts := make([]*joinPreparationJob, burst)
	s.simulationAction(func() {
		for i, sess := range live {
			if err := s.sendWindow(sess, 20, 20); err != nil {
				t.Errorf("window %d: %v", i, err)
			}
			receipts[i] = sess.livePreparation
		}
	})
	p := s.joinPreparationScheduler()
	for i := range burst {
		sess := joinPrepTestSession(t, s, fmt.Sprintf("JoinBurst%d", i))
		job, ok := p.reserve(sess)
		if !ok || !p.submit(job, joinPreparationPlan{target: joinPrepTestTarget(t, s, sess)}) {
			t.Fatalf("join %d was refused", i)
		}
		receipts = append(receipts, job)
		p.mu.Lock()
		active, queued := p.active, len(p.queue)
		p.mu.Unlock()
		if active > maxJoinPreparationJobs || queued > active {
			t.Fatalf("active=%d queued=%d exceeds %d", active, queued, maxJoinPreparationJobs)
		}
	}
	for i, job := range receipts {
		if job == nil {
			t.Fatalf("job %d was not staged", i)
		}
		joinPrepTestWait(t, job.done, "burst completion")
		if job.err != nil {
			t.Fatalf("job %d: %v", i, job.err)
		}
	}
	s.simulationAction(func() {
		for i, sess := range live {
			if sess.gone() || sess.livePreparation != nil || len(sess.queued) != 49 {
				t.Fatalf("live %d gone=%v queued=%d", i, sess.gone(), len(sess.queued))
			}
		}
	})
}

func TestJoinPreparationReleasesOwnerForIndependentAvatarMove(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once, releaseOnce sync.Once
	s := joinPrepTestServer(t, func(world.Pos) world.Block {
		once.Do(func() { close(started); <-release })
		return world.Air
	})
	sess := joinPrepTestSession(t, s, "PrepHandoff")
	target := joinPrepTestTarget(t, s, sess)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	core := attachmentCore{frontendCore: frontendCore{s: s}, attachment: &frontendAttachment{ctx: ctx}}
	observer, err := core.Admit(ctx, player.Profile{Name: "PrepObserver", UUID: offlineUUID("PrepObserver")}, player.Options{})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := observer.Next(ctx)
	if err != nil || initial.Kind != player.Snapshot {
		t.Fatalf("observer baseline kind=%d error=%v", initial.Kind, err)
	}
	p := newJoinPreparationScheduler(s, 1)
	t.Cleanup(p.close)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	job, ok := p.reserve(sess)
	if !ok || !p.submit(job, buildJoinPreparationPlan(target)) {
		t.Fatal("could not submit handoff preparation")
	}
	joinPrepTestWait(t, started, "handoff first unit")
	// Stop the scheduler at its bookkeeping boundary after the first
	// gameplay action. The independent public Move must still acquire the
	// gameplay owner; no scheduling delays or fairness guesses are needed.
	p.mu.Lock()
	locked := true
	defer func() {
		if locked {
			p.mu.Unlock()
		}
	}()
	moveDone := make(chan struct{})
	var applied bool
	var moveErr error
	go func() {
		applied, moveErr = observer.Move(ctx, player.Movement{X: 5, Y: 1, Z: 5})
		close(moveDone)
	}()
	releaseOnce.Do(func() { close(release) })
	joinPrepTestWait(t, moveDone, "independent observer move during unfinished preparation")
	if moveErr != nil || !applied {
		t.Fatalf("independent move applied=%v error=%v", applied, moveErr)
	}
	select {
	case <-job.done:
		t.Fatal("independent observer moved only after preparation completed")
	default:
	}
	if sess.state.Load() != StateConfiguration || sess.entityID.Load() != 0 || sess.active.Load() || sess.admitted {
		t.Fatal("independent observer saw an unfinished joining player")
	}
	update, err := observer.Next(ctx)
	if err != nil || update.Kind != player.Moved || update.Player.ID != observer.ID() || update.Player.Pose.X != 5 || update.Player.Pose.Z != 5 {
		t.Fatalf("independent move was not published while preparation remained pending: update=%+v error=%v", update, err)
	}
	p.mu.Unlock()
	locked = false
	joinPrepTestWait(t, job.done, "handoff preparation completion")
	if job.err != nil {
		t.Fatal(job.err)
	}
}

func TestJoinPreparationKnownHostCloseAbortsBeforePublication(t *testing.T) {
	var s *Server
	var sess *Session
	var once sync.Once
	s = joinPrepTestServer(t, func(world.Pos) world.Block {
		once.Do(func() { s.queueSimulationAction(func() { sess.closeQueue() }) })
		return world.Air
	})
	sess = joinPrepTestSession(t, s, "PrepHostClose")
	if s.joinPlayPrepared(sess) {
		t.Fatal("host-closed preparation admitted a player")
	}
	s.stopJoinPreparation()
	d := s.dims[dimOverworld]
	if sess.state.Load() != StateConfiguration || sess.entityID.Load() != 0 || sess.active.Load() || sess.admitted || sess.spawned.Load() || len(sess.sendCh) != 0 || len(d.skyTops) != 1 || len(d.skyGen) != 0 {
		t.Fatalf("host cancellation published state or continued preparation: phase=%d entity=%d tops=%d generated=%d packets=%d", sess.state.Load(), sess.entityID.Load(), len(d.skyTops), len(d.skyGen), len(sess.sendCh))
	}
	s.joinPreparer.mu.Lock()
	jobs := len(s.joinPreparer.jobs)
	s.joinPreparer.mu.Unlock()
	if jobs != 0 {
		t.Fatal("host cancellation retained its preparation slot")
	}
}

func TestJoinPreparationFinalRevalidationReplansSpawnAndSavedDestination(t *testing.T) {
	for _, saved := range []bool{false, true} {
		t.Run(fmt.Sprintf("saved_%v", saved), func(t *testing.T) {
			var s *Server
			var sess *Session
			var once sync.Once
			s = joinPrepTestServer(t, func(pos world.Pos) world.Block {
				once.Do(func() {
					s.queueSimulationAction(func() {
						if saved {
							s.savedPlayersMu.Lock()
							s.savedPlayers = map[string]playerPersist{sess.getName(): {Dim: dimOverworld, X: 320.5, Y: 0, Z: -160.5, PositionSaved: true, Health: 20, Food: 20}}
							s.savedPlayersMu.Unlock()
						} else {
							s.setWorldSpawn(320, 3, -160)
						}
					})
				})
				// Give the new spawn column a standable surface at Y=3.
				if pos == (world.Pos{X: 320, Y: 2, Z: -160}) {
					return world.Stone
				}
				return world.Air
			})
			s.gameRules["minecraft:respawn_radius"] = "0"
			sess = joinPrepTestSession(t, s, "PrepReplan")
			if !s.joinPlayPrepared(sess) {
				t.Fatal("changed destination did not replan and join")
			}
			pose := sess.position()
			wantY, wantZ := 3.0, -159.5
			wantCenterZ := -10
			if saved {
				wantY = 0
				wantZ = -160.5
				wantCenterZ = -11
			}
			if pose.X != 320.5 || pose.Y != wantY || pose.Z != wantZ || !sess.active.Load() || !sess.admitted || !sess.spawned.Load() {
				t.Fatalf("join restored stale destination: %+v", pose)
			}
			if _, warm := s.dims[dimOverworld].skyTops[[2]int{20, wantCenterZ}]; !warm {
				t.Fatal("new destination was not prepared before final join")
			}
			joins, announcedCenters, centerChunks := 0, 0, 0
			for _, packet := range readPumpQueue(t, sess) {
				switch packet.ID {
				case sess.ids().PlayJoinGame:
					joins++
				case sess.ids().PlaySetCenterChunk:
					r := protocol.NewPacketReader(packet.Data)
					x, xErr := r.VarInt()
					z, zErr := r.VarInt()
					if xErr != nil || zErr != nil || r.Remaining() != 0 || x != 20 || int(z) != wantCenterZ {
						t.Fatalf("announced center (%d, %d), want (20, %d)", x, z, wantCenterZ)
					}
					announcedCenters++
				case sess.ids().PlayChunkData:
					r := protocol.NewPacketReader(packet.Data)
					x, _ := r.Int()
					z, _ := r.Int()
					if x == 20 && int(z) == wantCenterZ {
						centerChunks++
					}
				}
			}
			if joins != 1 || announcedCenters != 1 || centerChunks != 1 || len(s.entities.All()) != 1 {
				t.Fatalf("replanning published joins=%d centers=%d center chunks=%d entities=%d", joins, announcedCenters, centerChunks, len(s.entities.All()))
			}
		})
	}
}

func TestJoinPreparationRepeatedTargetChangesRespectReplanLimit(t *testing.T) {
	var s *Server
	var plans sync.Map
	var changes atomic.Int32
	s = joinPrepTestServer(t, func(pos world.Pos) world.Block {
		// One sample per captured chunk is enough to identify a new job;
		// avoid taking scheduler locks for every cell in the fixture.
		if pos.Y != -16 || pos.X&15 != 0 || pos.Z&15 != 0 {
			return world.Air
		}
		s.joinPreparationMu.Lock()
		p := s.joinPreparer
		s.joinPreparationMu.Unlock()
		if p != nil {
			p.mu.Lock()
			var current *joinPreparationJob
			for job := range p.jobs {
				if job.running {
					current = job
					break
				}
			}
			p.mu.Unlock()
			if current != nil {
				if _, seen := plans.LoadOrStore(current, true); !seen {
					s.queueSimulationAction(func() {
						x, y, z := s.WorldSpawn()
						s.setWorldSpawn(int(x)+1600, int(y), int(z))
						changes.Add(1)
					})
				}
			}
		}
		return world.Air
	})
	sess := joinPrepTestSession(t, s, "PrepLimit")
	if s.joinPlayPrepared(sess) {
		t.Fatal("continually changing destination bypassed the retry bound")
	}
	s.stopJoinPreparation()
	if changes.Load() != maxJoinPreparationReplans+1 || sess.state.Load() != StateConfiguration || sess.entityID.Load() != 0 || sess.active.Load() || sess.admitted || len(sess.sendCh) != 0 || !sess.gone() {
		t.Fatalf("replan exhaustion changed lifecycle: changes=%d phase=%d entity=%d packets=%d closed=%v", changes.Load(), sess.state.Load(), sess.entityID.Load(), len(sess.sendCh), sess.gone())
	}
}

func TestJoinPreparationSchedulerCloseRetiresBuildingAndQueuedWork(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once, releaseOnce sync.Once
	s := joinPrepTestServer(t, func(world.Pos) world.Block {
		once.Do(func() { close(started); <-release })
		return world.Air
	})
	var sessions []*Session
	var plans []joinPreparationPlan
	for i := 0; i < 3; i++ {
		sess := joinPrepTestSession(t, s, fmt.Sprintf("PrepClose%d", i))
		sessions = append(sessions, sess)
		plans = append(plans, buildJoinPreparationPlan(joinPrepTestTarget(t, s, sess)))
	}
	p := newJoinPreparationScheduler(s, 3)
	t.Cleanup(p.close)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	first, _ := p.reserve(sessions[0])
	if !p.submit(first, plans[0]) {
		t.Fatal("could not submit running unit")
	}
	joinPrepTestWait(t, started, "running close unit")
	queued, _ := p.reserve(sessions[1])
	if !p.submit(queued, plans[1]) {
		t.Fatal("could not queue second unit")
	}
	building, _ := p.reserve(sessions[2])
	closed := make(chan struct{})
	go func() { p.close(); close(closed) }()
	joinPrepTestWait(t, queued.done, "shutdown queued job")
	joinPrepTestWait(t, building.done, "shutdown building job")
	select {
	case <-closed:
		t.Fatal("close did not join its running unit")
	default:
	}
	if p.submit(building, plans[2]) {
		t.Fatal("closed scheduler accepted a plan")
	}
	releaseOnce.Do(func() { close(release) })
	joinPrepTestWait(t, closed, "scheduler close")
	joinPrepTestWait(t, first.done, "shutdown running job")
	p.mu.Lock()
	jobs, queuedCount := len(p.jobs), len(p.queue)
	p.mu.Unlock()
	if jobs != 0 || queuedCount != 0 {
		t.Fatalf("closed scheduler retained jobs=%d queue=%d", jobs, queuedCount)
	}
}
