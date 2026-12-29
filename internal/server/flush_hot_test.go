package server

import (
	"fmt"
	"sync"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestFlushHotColumnAudienceSwapRemoveAndBlockBroadcast(t *testing.T) {
	s := simulationTestServer(t)
	s.ticking.Store(true)
	d := s.dims[dimOverworld]

	// Create 4 viewers in the same 8x8 tile (two 776, one 775, one outside column).
	v1 := entityViewer(t, s, 776, "Aud776A")
	v2 := entityViewer(t, s, 776, "Aud776B")
	v3 := entityViewer(t, s, 775, "Aud775")
	v4 := entityViewer(t, s, 776, "AudFar")

	setupCols := func(q *Session, cols [][2]int) {
		q.sentMu.Lock()
		q.queued = make(map[[2]int]bool, len(cols))
		q.sent = make(map[[2]int]bool, len(cols))
		for _, k := range cols {
			q.queued[k] = true
			q.setDeliveredLocked(k, true)
		}
		q.publishColumnsLocked(cols)
		q.sentMu.Unlock()
	}

	s.simulationAction(func() {
		setupCols(v1, [][2]int{{1, 1}, {2, 1}})
		setupCols(v2, [][2]int{{1, 1}})
		setupCols(v3, [][2]int{{1, 1}})
		setupCols(v4, [][2]int{{5, 5}})

		// Empty flush must be a clean no-op.
		s.blockChangesFlushStep()

		// Remove v1 from {1, 1} while keeping {2, 1} in the same tile,
		// then remove v2 completely from the tile to exercise swap-remove.
		v1.sentMu.Lock()
		delete(v1.queued, [2]int{1, 1})
		v1.forgetColumnLocked([2]int{1, 1})
		v1.sentMu.Unlock()

		v2.sentMu.Lock()
		delete(v2.queued, [2]int{1, 1})
		v2.forgetColumnLocked([2]int{1, 1})
		v2.sentMu.Unlock()

		// Re-add v1 to {1, 1} so v1 (776) and v3 (775) both watch {1, 1}, while v2 & v4 do not.
		v1.sentMu.Lock()
		v1.queued[[2]int{1, 1}] = true
		v1.publishColumnsLocked([][2]int{{1, 1}})
		v1.sentMu.Unlock()

		// Single-block update in chunk (1, 1).
		p1 := world.Pos{X: 18, Y: -60, Z: 19}
		d.w.SetBlock(p1, world.Stone)
		s.broadcastBlockState(d, p1, world.Stone)
		s.blockChangesFlushStep()

		countID := func(q *Session, id int32) int {
			n := 0
			for _, pkt := range entityPackets(t, q) {
				if pkt.id == id {
					n++
				}
			}
			return n
		}
		if got := countID(v1, v1.ids().PlayBlockUpdateCB); got != 1 {
			t.Fatalf("v1 single block updates = %d, want 1", got)
		}
		if got := countID(v3, v3.ids().PlayBlockUpdateCB); got != 1 {
			t.Fatalf("v3 (775) single block updates = %d, want 1", got)
		}
		if got := countID(v2, v2.ids().PlayBlockUpdateCB); got != 0 {
			t.Fatalf("v2 (forgotten) block updates = %d, want 0", got)
		}
		if got := countID(v4, v4.ids().PlayBlockUpdateCB); got != 0 {
			t.Fatalf("v4 (far) block updates = %d, want 0", got)
		}

		// Multi-block section update in chunk (1, 1).
		p2 := world.Pos{X: 19, Y: -60, Z: 19}
		d.w.SetBlock(p1, world.Dirt)
		d.w.SetBlock(p2, world.Dirt)
		s.broadcastBlockState(d, p1, world.Dirt)
		s.broadcastBlockState(d, p2, world.Dirt)
		s.blockChangesFlushStep()

		if got := countID(v1, v1.ids().PlaySectionBlocksUpdate); got != 1 {
			t.Fatalf("v1 section updates = %d, want 1", got)
		}
		if got := countID(v3, v3.ids().PlaySectionBlocksUpdate); got != 1 {
			t.Fatalf("v3 (775) section updates = %d, want 1", got)
		}
		if got := countID(v2, v2.ids().PlaySectionBlocksUpdate); got != 0 {
			t.Fatalf("v2 section updates = %d, want 0", got)
		}
	})
}

func TestFlushHotLightEdgeInteriorAndLargeCrowd(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 2
	s.SimulationDistance = 2
	s.ticking.Store(true)
	d := s.dims[dimOverworld]
	d.skylight = true

	mkViewer := func(name string, cx, cz int, dropNeighbor *[2]int) *Session {
		q := entityViewer(t, s, 776, name)
		q.info.ViewDistance = 2
		q.setPos(float64(cx*16)+8.5, -60, float64(cz*16)+8.5, 0, 0, true)
		q.sentMu.Lock()
		q.queued = make(map[[2]int]bool)
		q.sent = make(map[[2]int]bool)
		clear(q.delivered[:])
		var fresh [][2]int
		for dx := -3; dx <= 3; dx++ {
			for dz := -3; dz <= 3; dz++ {
				if !chunkInWindow(2, dx, dz) {
					continue
				}
				k := [2]int{cx + dx, cz + dz}
				q.queued[k] = true
				if dropNeighbor == nil || k != *dropNeighbor {
					q.setDeliveredLocked(k, true)
				}
				fresh = append(fresh, k)
			}
		}
		q.publishColumnsLocked(fresh)
		q.sentMu.Unlock()
		return q
	}

	s.simulationAction(func() {
		// Target column is (0, 0):
		// - interior viewer centered at (0, 0) with all neighbors delivered -> NO light update.
		// - missing-neighbor viewer centered at (0, 0) missing (1, 0) -> YES light update.
		// - border viewer centered at (3, 0): (0, 0) is on geometric view edge (dx=-3) -> YES light update.
		interior := mkViewer("LightInterior", 0, 0, nil)
		missing := [2]int{1, 0}
		partial := mkViewer("LightPartial", 0, 0, &missing)
		border := mkViewer("LightBorder", 3, 0, nil)

		// Add 270 extra interior viewers at (0, 0) so routeColumn exceeds 2*columnLaneSize (256)
		// and exercises the parallel collectLightCrowdEligible crowd path.
		crowd := make([]*Session, 270)
		for i := range crowd {
			crowd[i] = mkViewer(fmt.Sprintf("LightCrowd%03d", i), 0, 0, nil)
		}

		d.lightMu.Lock()
		ensureSkyChunk(d, 0, 0)
		d.lightDirty = nil
		d.skyDirty = map[[2]int]map[int]bool{{0, 0}: {0: true}}
		d.lightMu.Unlock()
		s.lightChangesFlushStep()

		countLight := func(q *Session) int {
			n := 0
			for _, pkt := range entityPackets(t, q) {
				if pkt.id == q.ids().PlayUpdateLight {
					n++
				}
			}
			return n
		}
		if got := countLight(interior); got != 0 {
			t.Fatalf("interior viewer got %d light packets, want 0", got)
		}
		if got := countLight(partial); got != 1 {
			t.Fatalf("partial-neighbor viewer got %d light packets, want 1", got)
		}
		if got := countLight(border); got != 1 {
			t.Fatalf("geometric-border viewer got %d light packets, want 1", got)
		}
		for i, q := range crowd {
			if got := countLight(q); got != 0 {
				t.Fatalf("crowd interior viewer %d got %d light packets, want 0", i, got)
			}
		}

		// Also verify zero-eligible crowd path skips lightUpdateBody cleanly.
		s.sessions.Delete(partial.id)
		s.sessions.Delete(border.id)
		d.lightMu.Lock()
		d.skyDirty = map[[2]int]map[int]bool{{0, 0}: {0: true}}
		d.lightMu.Unlock()
		s.lightChangesFlushStep()
		if got := countLight(interior); got != 0 {
			t.Fatalf("interior viewer after zero-eligible crowd got %d light packets, want 0", got)
		}
	})
}

func TestFlushHotMobEffectsLifecycleAndSpectator(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "EffPlayer")
	p.active.Store(true)
	p.setMode(GameModeSurvival)

	s.simulationAction(func() {
		// 1. Idle zero-effect player advances infiniteEffectAge and keeps flags clear.
		p.entityTicks = 12
		s.mobEffectTickStep()
		if !p.infiniteEffectAgeSet || p.infiniteEffectAge != 12 || p.effectSharedFlags != 0 {
			t.Fatalf("idle effect tick state: set=%v age=%d flags=%#x", p.infiniteEffectAgeSet, p.infiniteEffectAge, p.effectSharedFlags)
		}

		// 2. Spectator toggle with zero effects updates effectSharedFlags (0x20 <-> 0x00).
		p.setMode(GameModeSpectator)
		s.mobEffectTickStep()
		if p.effectSharedFlags != 0x20 {
			t.Fatalf("spectator shared flags = %#x, want 0x20", p.effectSharedFlags)
		}
		p.setMode(GameModeSurvival)
		s.mobEffectTickStep()
		if p.effectSharedFlags != 0 {
			t.Fatalf("survival shared flags = %#x, want 0", p.effectSharedFlags)
		}

		// 3. Adding and expiring an effect with a hidden lower-tier effect.
		s.clock.count = 100
		p.entityTicks = 13
		p.effMu.Lock()
		p.effects = map[int32]mobEffectInst{
			effectGlowing: {
				expiry:    101,
				born:      99,
				amplifier: 1,
				hidden:    &mobEffectInst{expiry: 102, born: 99, amplifier: 0},
			},
		}
		p.effMu.Unlock()
		s.mobEffectTickStep()
		if p.effectSharedFlags != 0x40 || len(p.effectDisplay.particles) == 0 {
			t.Fatalf("active glowing flags=%#x particles=%d", p.effectSharedFlags, len(p.effectDisplay.particles))
		}
		s.clock.count = 101
		p.entityTicks = 14
		s.mobEffectTickStep()
		p.effMu.Lock()
		downgraded, ok := p.effects[effectGlowing]
		p.effMu.Unlock()
		if !ok || downgraded.amplifier != 0 || downgraded.hidden != nil {
			t.Fatalf("expected downgrade to amp 0, got ok=%v inst=%+v", ok, downgraded)
		}
		s.clock.count = 102
		p.entityTicks = 15
		s.mobEffectTickStep()
		p.effMu.Lock()
		remaining := len(p.effects)
		p.effMu.Unlock()
		if remaining != 0 || p.effectSharedFlags != 0 || len(p.effectDisplay.particles) != 0 {
			t.Fatalf("post-expiry remaining=%d flags=%#x particles=%d", remaining, p.effectSharedFlags, len(p.effectDisplay.particles))
		}

		// 4. World entity (m.unbound) expires effects via mobEffectTickStep while cloud is ignored.
		mob := s.entities.Spawn(&Entity{
			Type:    mustEntityType("villager"),
			Dim:     dimOverworld,
			Living:  true,
			Health:  10,
			Effects: map[int32]mobEffectInst{effectSpeed: {expiry: 103, born: 100}},
		})
		cloud := s.entities.Spawn(&Entity{
			Type:    mustEntityType("area_effect_cloud"),
			Dim:     dimOverworld,
			Effects: map[int32]mobEffectInst{effectSpeed: {expiry: 103, born: 100}},
		})
		s.clock.count = 103
		s.mobEffectTickStep()
		if len(mob.Effects) != 0 {
			t.Fatalf("mob effect did not expire: %v", mob.Effects)
		}
		if len(cloud.Effects) != 1 {
			t.Fatalf("area_effect_cloud dose should not expire in mobEffectTickStep: %v", cloud.Effects)
		}
	})
}

func TestFlushHotSleepActiveSetLifecycle(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "SleepLifecycle")
	p.active.Store(true)
	p.setMode(GameModeSurvival)
	idle := entityViewer(t, s, 776, "SleepIdlePeer")
	idle.active.Store(true)
	idle.setMode(GameModeSurvival)

	s.simulationAction(func() {
		// Idle server leaves sleepActive empty.
		s.sleepTickStep()
		if len(s.flushHot.sleepActive) != 0 {
			t.Fatalf("idle sleepActive=%d, want 0", len(s.flushHot.sleepActive))
		}

		s.gameRules["minecraft:players_sleeping_percentage"] = "50"
		s.setDayTime(18000)
		occupyTestBed(t, s, p)
		if _, ok := s.flushHot.sleepActive[p]; !ok {
			t.Fatal("bed entry did not activate sleeper")
		}
		// Advance 99 ticks: still asleep, no night skip yet.
		for range 99 {
			s.sleepTickStep()
		}
		if !p.sleeping.Load() || p.sleepTicks.Load() != 99 || s.dayTime() != 18000 {
			t.Fatalf("tick 99 state: sleeping=%v ticks=%d day=%d", p.sleeping.Load(), p.sleepTicks.Load(), s.dayTime())
		}
		// Tick 100 triggers night skip (1 of 2 players >= 50%), waking p with sleepTicks=100.
		s.sleepTickStep()
		if p.sleeping.Load() || p.sleepTicks.Load() != 100 || s.dayTime() != 24000 {
			t.Fatalf("tick 100 night skip: sleeping=%v ticks=%d day=%d", p.sleeping.Load(), p.sleepTicks.Load(), s.dayTime())
		}
		// Ten post-wake ticks count 100..109 -> 0 and retire p from sleepActive.
		for range 10 {
			s.sleepTickStep()
		}
		if p.sleepTicks.Load() != 0 || len(s.flushHot.sleepActive) != 0 {
			t.Fatalf("post-wake countdown: ticks=%d active=%d", p.sleepTicks.Load(), len(s.flushHot.sleepActive))
		}

		// Newly registered session with persisted SleepTimer > 0 is discovered automatically.
		loaded := entityViewer(t, s, 776, "LoadedSleeper")
		loaded.active.Store(true)
		loaded.sleepTicks.Store(109)
		s.sleepTickStep()
		if loaded.sleepTicks.Load() != 0 || len(s.flushHot.sleepActive) != 0 {
			t.Fatalf("persisted SleepTimer did not finish: ticks=%d active=%d", loaded.sleepTicks.Load(), len(s.flushHot.sleepActive))
		}
	})
}

func TestFlushHotVehicleAndPlayerNoGravityBaseMetadata(t *testing.T) {
	s := simulationTestServer(t)
	viewer := entityViewer(t, s, 776, "VehViewer")
	player := entityViewer(t, s, 776, "VehPlayer")

	s.simulationAction(func() {
		// Tick once while player is already tracked in s.sessions (like at TCP accept)
		// before its body is spawned with NoGravity=true during Play join.
		s.vehicleTickStep()
		body := s.entities.Spawn(&Entity{
			Type:       EntityTypePlayer,
			UUID:       player.getUUID(),
			Dim:        dimOverworld,
			X:          0.5,
			Y:          -60,
			Z:          0.5,
			NoGravity:  true,
			javaPlayer: player,
		})
		player.setEntityID(body.ID)
		viewer.setTracked(body.ID, true)
		entityPackets(t, viewer)

		// Entity spawn sequence catches pre-tracked session's NoGravity=true body.
		s.vehicleTickStep()
		if body.hasBaseMetadataChange() {
			t.Fatal("initial player NoGravity metadata not flushed")
		}
		pkts := entityPackets(t, viewer)
		if len(pkts) == 0 || pkts[0].id != viewer.ids().PlayEntityMetadata {
			t.Fatalf("expected metadata packet for initial NoGravity, got %d packets", len(pkts))
		}

		// Subsequent setNoGravity(false) marks dirtyPlayerBase and flushes cleanly.
		body.setNoGravity(false)
		s.vehicleTickStep()
		if body.hasBaseMetadataChange() {
			t.Fatal("updated player NoGravity metadata not flushed")
		}
		pkts = entityPackets(t, viewer)
		if len(pkts) == 0 || pkts[0].id != viewer.ids().PlayEntityMetadata {
			t.Fatalf("expected metadata packet for setNoGravity(false), got %d packets", len(pkts))
		}

		// Unbound minecart hurt decay still runs via vehicleTickStep.
		cart := s.entities.Spawn(&Entity{
			Type:        mustEntityType("minecart"),
			Dim:         dimOverworld,
			VehHurtTime: 3,
			VehDamage:   5,
		})
		s.vehicleTickStep()
		if cart.VehHurtTime != 2 || cart.VehDamage != 4 {
			t.Fatalf("minecart hurt decay got time=%d dmg=%v, want 2/4", cart.VehHurtTime, cart.VehDamage)
		}
	})
}

func TestFlushHotEntityTrackIndexedMatchesPairable(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 2
	s.SimulationDistance = 2
	const n = 80 // > 64 so spatial nearby() paths execute

	players := make([]*Session, n)
	s.simulationAction(func() {
		for i := range players {
			name := fmt.Sprintf("Trk%03d", i)
			q := entityViewer(t, s, 776, name)
			q.info.ViewDistance = 2
			x := float64((i%10)*16) + 8.5
			z := float64((i/10)*16) + 8.5
			q.setPos(x, -60, z, 0, 0, true)
			q.sentMu.Lock()
			q.queued = make(map[[2]int]bool)
			q.sent = make(map[[2]int]bool)
			var fresh [][2]int
			for cx := -4; cx <= 16; cx++ {
				for cz := -4; cz <= 16; cz++ {
					k := [2]int{cx, cz}
					q.queued[k] = true
					q.setDeliveredLocked(k, true)
					fresh = append(fresh, k)
				}
			}
			q.publishColumnsLocked(fresh)
			q.sentMu.Unlock()
			e := s.entities.Spawn(&Entity{
				Type:       EntityTypePlayer,
				UUID:       q.getUUID(),
				Dim:        dimOverworld,
				X:          x,
				Y:          -60,
				Z:          z,
				javaPlayer: q,
			})
			q.setEntityID(e.ID)
			players[i] = q
		}
		mob := s.entities.Spawn(&Entity{
			Type:   mustEntityType("pig"),
			Dim:    dimOverworld,
			Living: true,
			X:      8.5,
			Y:      -60,
			Z:      8.5,
		})

		// Initial track establishes all baseline pairs.
		s.entityTrackStep()
		for _, q := range players {
			entityPackets(t, q)
		}

		// Idle tick emits zero packets.
		s.entityTrackStep()
		for i, q := range players {
			if pkts := entityPackets(t, q); len(pkts) != 0 {
				t.Fatalf("idle entityTrackStep emitted %d packets to player %d", len(pkts), i)
			}
		}

		// Move player 0 far across sections (0,0) -> (9,7) and move the mob (0,0) -> (5,5).
		players[0].setPos(9*16+8.5, -60, 7*16+8.5, 0, 0, true)
		mob.X, mob.Z = 5*16+8.5, 5*16+8.5
		s.entityTrackStep()

		// Verify every player's tracked set against pairableAt ground truth for player 0 and mob.
		p0Body, _ := s.entities.GetPtr(players[0].entityID.Load())
		p0x, _, p0z, _, _, _ := players[0].Pos()
		for i, q := range players {
			if i != 0 {
				wantP0 := s.pairableAt(q, p0Body, p0x, p0z)
				if got := q.tracksEntity(p0Body.ID); got != wantP0 {
					t.Fatalf("player %d tracks p0 = %v, want %v", i, got, wantP0)
				}
				peerBody, _ := s.entities.GetPtr(q.entityID.Load())
				px, _, pz, _, _, _ := q.Pos()
				wantPeer := s.pairableAt(players[0], peerBody, px, pz)
				if got := players[0].tracksEntity(peerBody.ID); got != wantPeer {
					t.Fatalf("p0 tracks player %d = %v, want %v", i, got, wantPeer)
				}
			}
			wantMob := s.pairable(q, mob)
			if got := q.tracksEntity(mob.ID); got != wantMob {
				t.Fatalf("player %d tracks mob = %v, want %v", i, got, wantMob)
			}
		}
	})
}

func TestFlushHotChunkTickActiveSetAndRaceSafety(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.stopChunkEncoder)
	sess, _ := chunkPumpFixture(t, s, 4, false)
	sess.rate, sess.burst = 0, 0
	s.sessions.Store(sess.id, sess)
	t.Cleanup(func() { s.sessions.Delete(sess.id) })

	// Membership sync discovers pre-populated pending columns.
	s.simulationAction(s.chunkTickStep)
	if len(sess.sendCh) != 0 {
		t.Fatal("streamed before ack")
	}

	// Concurrent ack + tickChunkConnections under -race must never lose wakeups.
	var ack protocol.Buffer
	ack.Float(4)
	ackBody := ack.Bytes()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 8 {
			s.handleChunkBatchReceived(sess, protocol.Packet{Data: ackBody})
		}
	}()
	for range 12 {
		s.simulationAction(s.chunkTickStep)
	}
	wg.Wait()
	for range 6 {
		s.simulationAction(s.chunkTickStep)
	}
	sess.sentMu.Lock()
	pending := len(sess.pending)
	sent := len(sess.sent)
	sess.sentMu.Unlock()
	if pending != 0 || sent != 4 {
		t.Fatalf("after concurrent ack/tick: pending=%d sent=%d, want 0/4", pending, sent)
	}

	// Once drained and quota saturated, chunkTickActive retires sess to 0.
	for range 4 {
		s.simulationAction(s.chunkTickStep)
	}
	s.flushHot.chunkMu.Lock()
	activeCount := len(s.flushHot.chunkTickActive)
	s.flushHot.chunkMu.Unlock()
	if activeCount != 0 {
		t.Fatalf("expected chunkTickActive to drain to 0, got %d", activeCount)
	}
}
