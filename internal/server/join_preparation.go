package server

import (
	"net"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"mc-go/api/player"
)

const (
	maxJoinPreparationJobs    = 32
	maxJoinPreparationRadius  = 32 // parseClientInfo's admitted maximum
	maxJoinPreparationSkips   = 64
	maxJoinPreparationReplans = 3
)

// The target contains detached routing scalars and immutable identities. Its
// dimension pointer identifies the owner of caches; only owned steps dereference
// it. Resolving a target neither restores session state nor creates an entity.
type joinPreparationTarget struct {
	dimension        *dimension
	cx, cz           int
	radius           int
	skylight         bool
	openingLightOnly bool
	incarnation      player.ID
}

type joinPreparationPlan struct {
	target       joinPreparationTarget
	facts, light [][2]int
	lightEnds    []int
}

func (s *Server) joinPreparationTargetOwned(sess *Session) (joinPreparationTarget, bool) {
	if s.ShuttingDown() || sess.gone() || sess.left || !sess.counted || sess.state.Load() != StateConfiguration {
		return joinPreparationTarget{}, false
	}
	d, _, _ := s.worldSpawnLevel()
	x, _, z := s.WorldSpawn()
	var saved playerPersist
	var ok bool
	if reentry := sess.reconfiguration.Load(); reentry != nil {
		if sess.persistenceSuperseded {
			return joinPreparationTarget{}, false
		}
		saved, ok = reentry.saved, true
	} else {
		saved, ok = s.savedPlayerForSession(sess)
	}
	if ok && saved.hasSavedPosition() {
		if restored := s.dimensionByName(saved.Dim); restored != nil {
			d, x, z = restored, saved.X, saved.Z
		}
	}
	radius := sess.viewRadius(s.currentViewDistance())
	if d == nil || radius < 1 || radius > maxJoinPreparationRadius {
		return joinPreparationTarget{}, false
	}
	cx, cz := chunkCenterAt(x, z)
	return joinPreparationTarget{dimension: d, cx: cx, cz: cz,
		radius: radius, skylight: d.skylight, openingLightOnly: sess.stagesOpeningJoin(d), incarnation: sess.ID()}, true
}

// buildJoinPreparationPlan is pure. It preserves sendWindow's ordered fresh
// columns and the first occurrence of each light column in its +/-2 traversal.
// Only active jobs hold these allocations. At radius 32 the two coordinate
// capacities total 9,530 entries (152,480 bytes on a 64-bit host); the temporary
// deduplication grid is 5,041 bytes. Thirty-two active jobs bound this storage,
// excluding ordinary slice headers, allocator overhead and garbage collection.
func buildJoinPreparationPlan(target joinPreparationTarget) joinPreparationPlan {
	plan := joinPreparationPlan{target: target}
	if target.radius < 1 || target.radius > maxJoinPreparationRadius {
		return plan
	}
	limit := target.radius + 1
	width := limit*2 + 1
	plan.facts = make([][2]int, 0, width*width)
	for dx := -limit; dx <= limit; dx++ {
		for dz := -limit; dz <= limit; dz++ {
			if chunkInWindow(target.radius, dx, dz) {
				plan.facts = append(plan.facts, [2]int{target.cx + dx, target.cz + dz})
			}
		}
	}
	queueOrder(plan.facts, target.cx, target.cz)
	if !target.skylight {
		return plan
	}
	lightLimit := limit + 2
	lightWidth := lightLimit*2 + 1
	seen := make([]bool, lightWidth*lightWidth)
	plan.light = make([][2]int, 0, len(seen))
	lightColumns := plan.facts
	if target.openingLightOnly {
		lightColumns = lightColumns[:min(len(lightColumns), initialChunkBatch)]
	}
	for _, key := range lightColumns {
		for dx := -2; dx <= 2; dx++ {
			for dz := -2; dz <= 2; dz++ {
				column := [2]int{key[0] + dx, key[1] + dz}
				index := (column[0]-target.cx+lightLimit)*lightWidth + column[1] - target.cz + lightLimit
				if !seen[index] {
					seen[index] = true
					plan.light = append(plan.light, column)
				}
			}
		}
	}
	return plan
}

type joinPreparationStep uint8

const (
	joinPreparationNone joinPreparationStep = iota
	joinPreparationFacts
	joinPreparationLight
)

type joinPreparationJob struct {
	scheduler                    *joinPreparationScheduler
	session                      *Session
	plan                         joinPreparationPlan
	live                         bool
	streamJoin                   bool                  // changes under sentMu on the simulation owner
	desired                      livePreparationTarget // simulation owner
	planGeneration               uint64                // simulation owner
	published                    int                   // simulation owner, indexes plan.facts
	factIndex, lightIndex        int                   // one scheduler, or direct owned test steps
	canceled                     atomic.Bool
	done                         chan struct{}
	err                          error // published by closing done
	submitted, running, finished bool  // scheduler.mu
	active                       bool  // scheduler.mu, holds one of maxJobs plans
}

// A single runtime goroutine schedules cache preparation, never accesses live
// gameplay state outside simulationAction, and never holds mu while entering
// ownership. Every session may hold one reservation: its records are bounded by
// admitted players plus pending sockets. Only maxJobs submitted jobs are active
// and own coordinate plans. The rest wait in submission order and are promoted
// as active jobs finish, so a login burst or a mass teleport is delayed instead
// of losing its connections.
type joinPreparationScheduler struct {
	server    *Server
	mu        sync.Mutex
	ready     *sync.Cond
	stopped   bool
	maxJobs   int
	jobs      map[*joinPreparationJob]struct{}
	bySession map[*Session]*joinPreparationJob
	queue     []*joinPreparationJob // active and runnable, rotated per turn
	waiting   []*joinPreparationJob // submitted, not yet active
	active    int
	wg        sync.WaitGroup
}

func newJoinPreparationScheduler(s *Server, maxJobs int) *joinPreparationScheduler {
	p := &joinPreparationScheduler{server: s, maxJobs: maxJobs,
		jobs: make(map[*joinPreparationJob]struct{}), bySession: make(map[*Session]*joinPreparationJob)}
	p.ready = sync.NewCond(&p.mu)
	p.wg.Add(1)
	go p.work()
	return p
}

func (s *Server) joinPreparationScheduler() *joinPreparationScheduler {
	s.joinPreparationMu.Lock()
	defer s.joinPreparationMu.Unlock()
	if s.ShuttingDown() {
		return nil
	}
	if s.joinPreparer == nil {
		s.joinPreparer = newJoinPreparationScheduler(s, maxJoinPreparationJobs)
	}
	return s.joinPreparer
}

func (p *joinPreparationScheduler) reserve(sess *Session) (*joinPreparationJob, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped || p.server.ShuttingDown() || p.bySession[sess] != nil {
		return nil, false
	}
	job := &joinPreparationJob{scheduler: p, session: sess, done: make(chan struct{})}
	p.jobs[job] = struct{}{}
	p.bySession[sess] = job
	return job, true
}

func (p *joinPreparationScheduler) submit(job *joinPreparationJob, plan joinPreparationPlan) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped || job.scheduler != p || job.submitted || job.finished || job.canceled.Load() {
		return false
	}
	// A reservation is submitted exactly once by its connection goroutine.
	// A plan holding only its target is built when the job first runs.
	job.plan, job.submitted = plan, true
	p.waiting = append(p.waiting, job)
	p.promoteLocked()
	return true
}

// promoteLocked moves the longest-waiting jobs into free active slots.
func (p *joinPreparationScheduler) promoteLocked() {
	for !p.stopped && p.active < p.maxJobs && len(p.waiting) > 0 {
		job := p.waiting[0]
		p.waiting[0] = nil
		if p.waiting = p.waiting[1:]; len(p.waiting) == 0 {
			p.waiting = nil
		}
		job.active = true
		p.active++
		p.queue = append(p.queue, job)
		p.ready.Signal()
	}
}

func removePreparationJob(jobs []*joinPreparationJob, job *joinPreparationJob) []*joinPreparationJob {
	if i := slices.Index(jobs, job); i >= 0 {
		return slices.Delete(jobs, i, i+1)
	}
	return jobs
}

func (p *joinPreparationScheduler) finishLocked(job *joinPreparationJob, err error) {
	if job.finished {
		return
	}
	job.finished, job.err = true, err
	if job.active {
		p.queue = removePreparationJob(p.queue, job)
		job.active = false
		p.active--
	} else if job.submitted {
		p.waiting = removePreparationJob(p.waiting, job)
	}
	delete(p.jobs, job)
	if p.bySession[job.session] == job {
		delete(p.bySession, job.session)
	}
	// Completion receipts retain no coordinate arrays while their connection
	// waits to reenter the owner for final admission.
	job.plan = joinPreparationPlan{}
	close(job.done)
	p.promoteLocked()
}

func (job *joinPreparationJob) cancel() {
	job.canceled.Store(true)
	p := job.scheduler
	if p == nil {
		return
	}
	p.mu.Lock()
	if !job.running {
		p.finishLocked(job, net.ErrClosed)
	}
	p.mu.Unlock()
}

func (p *joinPreparationScheduler) work() {
	defer p.wg.Done()
	for {
		p.mu.Lock()
		for len(p.queue) == 0 && !p.stopped {
			p.ready.Wait()
		}
		if p.stopped {
			p.mu.Unlock()
			return
		}
		job := p.queue[0]
		copy(p.queue, p.queue[1:])
		p.queue[len(p.queue)-1] = nil
		p.queue = p.queue[:len(p.queue)-1]
		if job.finished {
			p.mu.Unlock()
			continue
		}
		job.running = true
		p.mu.Unlock()
		if !job.live && job.plan.facts == nil {
			job.plan = buildJoinPreparationPlan(job.plan.target)
		}
		var complete bool
		var err error
		retired := false
		var detached *joinRawTerrainWork
		p.server.simulationAction(func() {
			if job.live {
				_, complete, err = p.server.stepLivePreparationOwned(job)
			} else {
				_, complete, err, detached = p.server.joinPreparationTurnOwned(job, true)
			}
			if job.live && (complete || err != nil) {
				// The terminal unit has returned. Retire its reservation before
				// deferred actions drain: completion cleared the pump gate, so
				// leaving bySession would reject a window staged at that boundary.
				p.mu.Lock()
				job.running = false
				if p.stopped || job.canceled.Load() {
					err = net.ErrClosed
				}
				p.finishLocked(job, err)
				p.mu.Unlock()
				retired = true
			}
		})
		if detached != nil {
			result := generateRawTerrain(detached.keys, detached.workers, &job.canceled, detached.batch.Terrain)
			p.server.simulationAction(func() {
				complete, err = p.server.finishJoinRawTerrainOwned(job, detached, result)
			})
		}
		if !retired {
			// Ordinary units release ownership before scheduler bookkeeping.
			// In particular a scheduler-mutex contender cannot extend a cold
			// unit's owner turn or block unrelated gameplay behind that unit.
			p.mu.Lock()
			job.running = false
			if p.stopped || job.canceled.Load() {
				err = net.ErrClosed
			}
			if complete || err != nil {
				p.finishLocked(job, err)
			} else {
				p.queue = append(p.queue, job)
			}
			p.mu.Unlock()
		}
		// Let runnable gameplay callers contend between complete owner turns.
		runtime.Gosched()
	}
}

func (p *joinPreparationScheduler) close() {
	p.mu.Lock()
	p.stopped = true
	p.waiting = nil
	for job := range p.jobs {
		job.canceled.Store(true)
		if !job.running {
			p.finishLocked(job, net.ErrClosed)
		}
	}
	p.queue = nil
	p.ready.Broadcast()
	p.mu.Unlock()
	p.wg.Wait()
}

func (s *Server) stopJoinPreparation() {
	s.joinPreparationMu.Lock()
	p := s.joinPreparer
	s.joinPreparationMu.Unlock()
	if p != nil {
		p.close()
	}
}

func (s *Server) joinColumnFactsWarmOwned(d *dimension, key [2]int) bool {
	if d.skylight {
		d.lightMu.Lock()
		_, counts := d.nonEmptyCnt[key]
		_, tops := d.skyTops[key]
		d.lightMu.Unlock()
		if !counts || !tops {
			return false
		}
	}
	if s.randColumns == nil {
		return true
	}
	s.randMu.Lock()
	defer s.randMu.Unlock()
	column := s.randColumns[randColumnKey{dim: d.name, x: key[0], z: key[1]}]
	firstCold, _ := nextSectionWithFlag(column, 0, d.sections(), 0, true)
	return firstCold == d.sections()
}

// Each turn completes at most one cold facts column or light initialization,
// including its entire flood. Even already-warm overlap scans yield after a
// fixed number of checks. A whole light initialization can exceed a tick budget;
// this is an ownership boundary, not a wall-clock deadline or parallel lighting.
func (s *Server) stepJoinPreparationOwned(job *joinPreparationJob) (joinPreparationStep, bool, error) {
	step, complete, err, _ := s.joinPreparationTurnOwned(job, false)
	return step, complete, err
}

func (s *Server) joinPreparationCurrentOwned(job *joinPreparationJob) bool {
	sess, target := job.session, job.plan.target
	return !job.canceled.Load() && !s.ShuttingDown() && !sess.gone() && !sess.left &&
		sess.counted && !sess.persistenceSuperseded &&
		sess.state.Load() == StateConfiguration && sess.ID() == target.incarnation &&
		target.dimension != nil && s.dims[target.dimension.name] == target.dimension
}

func (s *Server) joinPreparationTurnOwned(job *joinPreparationJob, detachTerrain bool) (joinPreparationStep, bool, error, *joinRawTerrainWork) {
	if !s.joinPreparationCurrentOwned(job) {
		return joinPreparationNone, true, net.ErrClosed, nil
	}
	d := job.plan.target.dimension
	for range maxJoinPreparationSkips {
		if job.factIndex < len(job.plan.facts) {
			key := job.plan.facts[job.factIndex]
			if s.joinColumnFactsWarmOwned(d, key) {
				job.factIndex++
				continue
			}
			if detachTerrain {
				if work := captureJoinRawTerrain(d, key, joinPreparationFacts, job.factIndex); work != nil {
					return joinPreparationNone, false, nil, work
				}
			}
			job.factIndex++
			s.warmSectionFlags(d, key[0], key[1])
			return joinPreparationFacts, false, nil, nil
		}
		if job.lightIndex < len(job.plan.light) {
			key := job.plan.light[job.lightIndex]
			d.lightMu.Lock()
			if d.skyGen[key] {
				job.lightIndex++
				d.lightMu.Unlock()
				continue
			}
			if detachTerrain {
				first := firstJoinLightCountKey(key)
				if joinLightCountColdLocked(d, first) {
					if work := captureJoinRawTerrain(d, first, joinPreparationLight, job.lightIndex); work != nil {
						d.lightMu.Unlock()
						return joinPreparationNone, false, nil, work
					}
				}
			}
			job.lightIndex++
			ensureSkyChunk(d, key[0], key[1])
			d.lightMu.Unlock()
			return joinPreparationLight, false, nil, nil
		}
		return joinPreparationNone, true, nil, nil
	}
	return joinPreparationNone, false, nil, nil
}

// prepareConfigurationJoin lets a cold generating Overworld send its existing
// Configuration keepalives while the destination warms. Admission and target
// revalidation still happen after the client's Finish Configuration response.
func (s *Server) prepareConfigurationJoin(sess *Session, keepAlive *configurationKeepAlive) bool {
	if sess.ver.Protocol != ProtocolVersion {
		return true
	}
	destination := func() (target joinPreparationTarget, ok bool) {
		s.simulationAction(func() {
			if sess.hasSlot || sess.persistenceSuperseded {
				return
			}
			target, ok = s.joinPreparationTargetOwned(sess)
			ok = ok && target.openingLightOnly && !s.configurationAdmissionRefusal(sess).hasTranslation() &&
				s.checkPlayerCapacityOwned(&sess.playerRecord) == nil
		})
		return target, ok
	}
	target, ok := destination()
	for replan := 0; ok && replan <= maxJoinPreparationReplans; replan++ {
		p := s.joinPreparationScheduler()
		if p == nil {
			return false
		}
		job, reserved := p.reserve(sess)
		if !reserved {
			return false
		}
		if !p.submit(job, joinPreparationPlan{target: target}) {
			job.cancel()
			return false
		}
		if _, err := sess.readConfigurationUntilReady(-1, keepAlive, time.Time{}, job.done); err != nil {
			job.cancel()
			return false
		}
		if job.err != nil {
			return false
		}
		current, valid := destination()
		if current == target {
			return true
		}
		target, ok = current, valid
	}
	return true
}

// Initial joins wait outside ownership while their destination caches warm.
// Every packet, entity and admission side effect remains in joinPlayOwned.
// Known host/session/runtime cancellation stops between complete steps. As in
// the original join, peer EOF is not detected until the packet reader resumes.
func (s *Server) joinPlayPrepared(sess *Session) bool {
	for replan := 0; replan <= maxJoinPreparationReplans; replan++ {
		p := s.joinPreparationScheduler()
		if p == nil {
			break
		}
		job, ok := p.reserve(sess)
		if !ok {
			break
		}
		var target joinPreparationTarget
		s.simulationAction(func() { target, ok = s.joinPreparationTargetOwned(sess) })
		if !ok {
			job.cancel()
			break
		}
		if !p.submit(job, joinPreparationPlan{target: target}) {
			job.cancel()
			break
		}
		select {
		case <-job.done:
		case <-sess.done:
			job.cancel()
		case <-s.runtimeCtx.Done():
			job.cancel()
		}
		// Cancellation of a running step retains its reservation until that
		// step completes. The connection itself need not wait for the flood.
		if job.canceled.Load() || sess.gone() || s.ShuttingDown() {
			break
		}
		if job.err != nil {
			break
		}
		joined, changed := false, false
		s.simulationAction(func() {
			current, valid := s.joinPreparationTargetOwned(sess)
			if !valid {
				return
			}
			if current != target {
				changed = true
				return
			}
			joined = s.joinPlayOwned(sess)
		})
		if joined {
			return true
		}
		if !changed {
			break
		}
	}
	// Finish Configuration was already acknowledged. Close without inventing
	// a configuration or pre-Join play packet for resource/cancellation failure.
	sess.closeQueue()
	return false
}
