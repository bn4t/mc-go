package server

import (
	"context"
	"math"
	"sync"
	"testing"

	"mc-go/api/event"
	"mc-go/api/plugin"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func newMovementParityPlayer(t *testing.T, s *Server, name string, x, y, z float64, mode byte) *Session {
	t.Helper()
	var q *Session
	s.simulationAction(func() {
		q = &Session{
			id:     s.nextID.Add(1),
			server: s,
			ver:    LatestVersion(),
			done:   make(chan struct{}),
			info:   clientInfo{Locale: "en_us", MainHand: 1, ViewDistance: 2},
		}
		q.java, q.core = q, s
		q.profile, _ = s.javaProfileFor(ProtocolVersion)
		q.initOutbound()
		q.setIdentity(name, offlineUUID(name))
		q.dim.Store(s.dims[dimOverworld])
		q.initSurvival()
		q.modeMu.Lock()
		q.gameMode = mode
		q.modeMu.Unlock()
		q.state.Store(StatePlay)
		s.track(q)
		if err := s.reservePlayerOwned(t.Context(), &q.playerRecord); err != nil {
			t.Fatal(name, err)
		}
		q.setPos(x, y, z, 0, 0, true)
		q.centerX, q.centerZ = chunkCenterAt(x, z)
		q.centerSet = true
		q.liveTarget = joinPreparationTarget{
			dimension:   q.dimension(),
			cx:          q.centerX,
			cz:          q.centerZ,
			radius:      2,
			incarnation: q.ID(),
		}
		q.liveTargetSet = true
		q.queued = make(map[[2]int]bool)
		q.sent = make(map[[2]int]bool)
		for dx := -3; dx <= 3; dx++ {
			for dz := -3; dz <= 3; dz++ {
				if chunkInWindow(2, dx, dz) {
					k := [2]int{q.centerX + dx, q.centerZ + dz}
					q.sent[k] = true
					q.queued[k] = true
				}
			}
		}
		e := s.entities.Spawn(&Entity{
			Type:       EntityTypePlayer,
			UUID:       q.getUUID(),
			Dim:        dimOverworld,
			X:          x,
			Y:          y,
			Z:          z,
			javaPlayer: q,
		})
		q.setEntityID(e.ID)
		s.commitPlayerAdmissionOwned(&q.playerRecord)
		q.spawned.Store(true)
		q.loaded.Store(true)
		q.teleportAck.Store(-1)
	})
	return q
}

func drainSessionPackets(q *Session) []sendPkt {
	var out []sendPkt
	for len(q.sendCh) > 0 {
		pkt := <-q.sendCh
		cp := sendPkt{id: pkt.id, data: append([]byte(nil), pkt.data...)}
		q.retireOutbound(pkt)
		out = append(out, cp)
	}
	return out
}

func makeMovePosPacket(x, y, z float64, flags byte) protocol.Packet {
	var buf protocol.Buffer
	buf.Double(x)
	buf.Double(y)
	buf.Double(z)
	buf.Byte(flags)
	return protocol.Packet{ID: IDPlayMovePosSB, Data: buf.Bytes()}
}

func makeMoveRotPacket(yaw, pitch float32, flags byte) protocol.Packet {
	var buf protocol.Buffer
	buf.Float(yaw)
	buf.Float(pitch)
	buf.Byte(flags)
	return protocol.Packet{ID: IDPlayMoveRotSB, Data: buf.Bytes()}
}

func makeMoveStatusPacket(flags byte) protocol.Packet {
	return protocol.Packet{ID: IDPlayMoveStatusSB, Data: []byte{flags}}
}

func TestMovementBatchCollisionAndRubberband(t *testing.T) {
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	s.gameRules["minecraft:locator_bar"] = "false"
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := newMovementParityPlayer(t, s, "WallTest", 8.5, -60, 8.5, GameModeSurvival)
	w := q.world()
	// Place a 2-block wall at X=10, Z=8.
	w.SetBlock(world.Pos{X: 10, Y: -60, Z: 8}, world.Stone)
	w.SetBlock(world.Pos{X: 10, Y: -59, Z: 8}, world.Stone)
	drainSessionPackets(q)

	// Step toward open space (X=9.2) succeeds.
	s.playPacketAction(q, makeMovePosRotPacket(9.2, -60, 8.5, 90, 5, 1), (*Server).handleMove)
	x, y, z, yaw, pitch, onGround := q.Pos()
	if x != 9.2 || y != -60 || z != 8.5 || yaw != 90 || pitch != 5 || !onGround {
		t.Fatalf("open move failed: pos=(%g,%g,%g) rot=(%g,%g) ground=%v", x, y, z, yaw, pitch, onGround)
	}

	// Step into stone wall (X=10.1) must be rejected and rubberband with SyncPos.
	drainSessionPackets(q)
	s.playPacketAction(q, makeMovePosRotPacket(10.1, -60, 8.5, 90, 5, 1), (*Server).handleMove)
	x, _, _, _, _, _ = q.Pos()
	if x != 9.2 {
		t.Fatalf("wall move was not rejected: x=%g, want 9.2", x)
	}
	pkts := drainSessionPackets(q)
	sawSync := false
	for _, p := range pkts {
		if p.id == q.ids().PlaySyncPos {
			sawSync = true
			break
		}
	}
	if !sawSync {
		t.Fatal("expected SyncPos rubberband packet on wall collision")
	}

	// Acknowledge pending teleport so subsequent moves are accepted.
	q.teleportAck.Store(-1)

	// Spectator passes straight through the same wall.
	q.modeMu.Lock()
	q.gameMode = GameModeSpectator
	q.modeMu.Unlock()
	s.playPacketAction(q, makeMovePosPacket(10.1, -60, 8.5, 0), (*Server).handleMove)
	x, _, _, _, _, _ = q.Pos()
	if x != 10.1 {
		t.Fatalf("spectator blocked by wall: x=%g", x)
	}
}

func TestMovementBatchPacketFormsAndInvalidNumbers(t *testing.T) {
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	s.gameRules["minecraft:locator_bar"] = "false"
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := newMovementParityPlayer(t, s, "Forms", 4.5, -60, 4.5, GameModeSurvival)

	// Pos-only preserves rotation.
	s.playPacketAction(q, makeMoveRotPacket(120, -15, 1), (*Server).handleMove)
	s.playPacketAction(q, makeMovePosPacket(4.75, -60, 4.5, 1), (*Server).handleMove)
	x, y, z, yaw, pitch, onGround := q.Pos()
	if x != 4.75 || y != -60 || z != 4.5 || yaw != 120 || pitch != -15 || !onGround {
		t.Fatalf("pos-only after rot mismatch: (%g,%g,%g) (%g,%g) ground=%v", x, y, z, yaw, pitch, onGround)
	}

	// Status-only updates ground flag while preserving pos and rot.
	s.playPacketAction(q, makeMoveStatusPacket(0), (*Server).handleMove)
	x, y, z, yaw, pitch, onGround = q.Pos()
	if x != 4.75 || y != -60 || z != 4.5 || yaw != 120 || pitch != -15 || onGround {
		t.Fatalf("status-only mismatch: (%g,%g,%g) (%g,%g) ground=%v", x, y, z, yaw, pitch, onGround)
	}

	// NaN disconnects player cleanly.
	s.playPacketAction(q, makeMovePosRotPacket(math.NaN(), -60, 4.5, 0, 0, 1), (*Server).handleMove)
	if !q.closing.Load() {
		t.Fatal("NaN position did not trigger disconnect")
	}
}

func TestMovementBatchStuckBlocksParity(t *testing.T) {
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	s.gameRules["minecraft:locator_bar"] = "false"
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	w := s.dims[dimOverworld].w

	// 1. Cobweb resets fall distance.
	webPlayer := newMovementParityPlayer(t, s, "Web", 20.5, -60, 20.5, GameModeSurvival)
	w.SetBlock(world.Pos{X: 21, Y: -60, Z: 20}, world.BlockStateMust("cobweb"))
	webPlayer.terrain.prepare(w, 20.5, -60, 20.5)
	webPlayer.fallDistance = 12
	s.playPacketAction(webPlayer, makeMovePosPacket(21.4, -60, 20.5, 0), (*Server).handleMove)
	if webPlayer.fallDistance != 0 {
		t.Fatalf("cobweb did not reset fallDistance: got %g", webPlayer.fallDistance)
	}

	// 2. Mature sweet berry bush damages on >= 0.003 horizontal move and resets fall distance.
	berryPlayer := newMovementParityPlayer(t, s, "Berry", 36.5, -60, 20.5, GameModeSurvival)
	w.SetBlock(world.Pos{X: 37, Y: -60, Z: 20}, mkBlockState(t, "sweet_berry_bush", map[string]string{"age": "2"}))
	berryPlayer.terrain.prepare(w, 36.5, -60, 20.5)
	berryPlayer.fallDistance = 9
	s.playPacketAction(berryPlayer, makeMovePosPacket(37.4, -60, 20.5, 1), (*Server).handleMove)
	if berryPlayer.fallDistance != 0 {
		t.Fatalf("berry bush did not reset fallDistance: got %g", berryPlayer.fallDistance)
	}
	if berryPlayer.health >= 20 {
		t.Fatalf("mature sweet berry bush did not hurt mover: health=%g", berryPlayer.health)
	}

	// 3. Powder snow marks IsInPowderSnow, resets fall distance, and clears when stepping back into prepared air.
	powderPlayer := newMovementParityPlayer(t, s, "Powder", 52.5, -60, 20.5, GameModeSurvival)
	w.SetBlock(world.Pos{X: 53, Y: -60, Z: 20}, world.BlockStateMust("powder_snow"))
	powderPlayer.terrain.prepare(w, 52.5, -60, 20.5)
	powderPlayer.fallDistance = 10
	s.playPacketAction(powderPlayer, makeMovePosPacket(53.4, -60, 20.5, 0), (*Server).handleMove)
	e, _ := s.entities.GetPtr(powderPlayer.entityID.Load())
	if !e.IsInPowderSnow {
		t.Fatal("entering powder snow did not set IsInPowderSnow")
	}
	if powderPlayer.fallDistance != 0 {
		t.Fatalf("powder snow did not reset fallDistance: got %g", powderPlayer.fallDistance)
	}
	// Step away into pure air neighborhood and prepare terrain: IsInPowderSnow must clear!
	s.playPacketAction(powderPlayer, makeMovePosPacket(50.5, -60, 20.5, 1), (*Server).handleMove)
	powderPlayer.terrain.prepare(w, 50.5, -60, 20.5)
	s.playPacketAction(powderPlayer, makeMovePosPacket(50.6, -60, 20.5, 1), (*Server).handleMove)
	if e.IsInPowderSnow {
		t.Fatal("leaving powder snow into prepared air did not clear IsInPowderSnow")
	}
}

func TestMovementBatchFallDistanceAndZeroFallLanding(t *testing.T) {
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	s.gameRules["minecraft:locator_bar"] = "false"
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	w := s.dims[dimOverworld].w

	// Walking horizontally on honey_block or up-tip dripstone with fallDistance==0
	// must NOT deal fall damage or emit honey slide sound.
	q := newMovementParityPlayer(t, s, "ZeroFall", 8.5, -60, 40.5, GameModeSurvival)
	w.SetBlock(world.Pos{X: 8, Y: -61, Z: 40}, world.BlockStateMust("honey_block"))
	w.SetBlock(world.Pos{X: 9, Y: -61, Z: 40}, mkBlockState(t, "pointed_dripstone", map[string]string{"thickness": "tip", "vertical_direction": "up"}))
	drainSessionPackets(q)
	s.playPacketAction(q, makeMovePosPacket(8.7, -60, 40.5, 1), (*Server).handleMove)
	s.playPacketAction(q, makeMovePosPacket(9.4, -60, 40.5, 1), (*Server).handleMove)
	if q.health != 20 {
		t.Fatalf("zero-fall grounded move dealt damage: health=%g", q.health)
	}
	for _, p := range drainSessionPackets(q) {
		if p.id == q.ids().PlaySound {
			t.Fatal("unexpected fall/slide sound on zero-fall grounded move")
		}
	}

	// Real 8.4-block fall accumulates fallDistance and deals 5 damage on landing.
	faller := newMovementParityPlayer(t, s, "Faller", 24.5, -51.6, 40.5, GameModeSurvival)
	s.playPacketAction(faller, makeMovePosPacket(24.5, -55.0, 40.5, 0), (*Server).handleMove)
	s.playPacketAction(faller, makeMovePosPacket(24.5, -60.0, 40.5, 1), (*Server).handleMove)
	if faller.health != 15 || faller.fallDistance != 0 {
		t.Fatalf("8.4-block fall got health=%g fallDistance=%g, want health=15 fallDistance=0", faller.health, faller.fallDistance)
	}
}

func TestMovementBatchVehicleElytraSwimming(t *testing.T) {
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	s.gameRules["minecraft:locator_bar"] = "false"
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	w := s.dims[dimOverworld].w

	// 1. Passenger ignores position changes on handleMove and updates rotation only.
	rider := newMovementParityPlayer(t, s, "Rider", 8.5, -60, 60.5, GameModeSurvival)
	boat := s.entities.Spawn(&Entity{
		Type:       mustEntityType("oak_boat"),
		Dim:        dimOverworld,
		X:          8.5,
		Y:          -60,
		Z:          60.5,
		Passengers: []int32{rider.entityID.Load()},
		VehAnchor:  [3]float64{8.5, -60, 60.5},
	})
	rider.riding.Store(boat.ID)
	s.playPacketAction(rider, makeMovePosRotPacket(15.5, -58, 60.5, 75, -10, 1), (*Server).handleMove)
	x, y, z, yaw, pitch, _ := rider.Pos()
	if x != 8.5 || y != -60 || z != 60.5 || yaw != 75 || pitch != -10 {
		t.Fatalf("passenger handleMove wrong pose: (%g,%g,%g) (%g,%g)", x, y, z, yaw, pitch)
	}

	// 2. Elytra flight moves cleanly through open air.
	glider := newMovementParityPlayer(t, s, "Glider", 24.5, -50, 60.5, GameModeSurvival)
	glider.fallFlying = true
	s.playPacketAction(glider, makeMovePosRotPacket(26.0, -50.25, 60.5, 90, 5, 0), (*Server).handleMove)
	x, y, _, _, _, onGround := glider.Pos()
	if x != 26.0 || y != -50.25 || onGround {
		t.Fatalf("elytra move failed: (%g,%g) ground=%v", x, y, onGround)
	}

	// 3. Swimming pose (height 0.6) fits under a 1-block ceiling where standing (1.8) is blocked.
	swimmer := newMovementParityPlayer(t, s, "Swimmer", 40.5, -60, 60.5, GameModeSurvival)
	w.SetBlock(world.Pos{X: 41, Y: -59, Z: 60}, world.Stone)
	s.playPacketAction(swimmer, makeMovePosPacket(41.4, -60, 60.5, 1), (*Server).handleMove)
	x, _, _, _, _, _ = swimmer.Pos()
	if x != 40.5 {
		t.Fatalf("standing player passed under 1-block ceiling: x=%g", x)
	}
	swimmer.teleportAck.Store(-1)
	swimmer.swimming = true
	s.entities.mu.Lock()
	s.entities.byID[swimmer.entityID.Load()].Pose = 3 // swimming
	s.entities.mu.Unlock()
	s.playPacketAction(swimmer, makeMovePosPacket(41.4, -60, 60.5, 0), (*Server).handleMove)
	x, _, _, _, _, _ = swimmer.Pos()
	if x != 41.4 {
		t.Fatalf("swimming player blocked under 1-block ceiling: x=%g", x)
	}
}

func TestMovementBatchHooksAndEventBusFastPath(t *testing.T) {
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	s.gameRules["minecraft:locator_bar"] = "false"
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := newMovementParityPlayer(t, s, "Hooked", 8.5, -60, 80.5, GameModeSurvival)

	if s.hooks.HasMoveHooks() || s.bus.HasSubscribers() {
		t.Fatal("expected empty hooks and bus initially")
	}

	// Register a move hook that vetoes moves past X=9.0.
	unhook := s.hooks.OnMove(context.Background(), 0, func(_ context.Context, m *plugin.Move) bool {
		return m.To.X <= 9.0
	})
	if !s.hooks.HasMoveHooks() {
		t.Fatal("HasMoveHooks should be true while hook is active")
	}
	ch, unsub := s.bus.Subscribe(event.TopicPlayerMove, 4)
	if !s.bus.HasSubscribers() {
		t.Fatal("HasSubscribers should be true while subscribed")
	}

	s.playPacketAction(q, makeMovePosPacket(9.5, -60, 80.5, 1), (*Server).handleMove)
	x, _, _, _, _, _ := q.Pos()
	if x != 8.5 {
		t.Fatalf("vetoed move was accepted: x=%g", x)
	}
	q.teleportAck.Store(-1)

	s.playPacketAction(q, makeMovePosPacket(8.9, -60, 80.5, 1), (*Server).handleMove)
	x, _, _, _, _, _ = q.Pos()
	if x != 8.9 {
		t.Fatalf("allowed move rejected: x=%g", x)
	}
	select {
	case ev := <-ch:
		mv, ok := ev.Data.(PlayerMove)
		if !ok || mv.X != 8.9 || mv.FromX != 8.5 {
			t.Fatalf("unexpected PlayerMove event: %#v", ev)
		}
	default:
		t.Fatal("missing PlayerMove event on bus")
	}

	unhook()
	unsub()
	unsub() // idempotent check
	if s.hooks.HasMoveHooks() || s.bus.HasSubscribers() {
		t.Fatal("fast path flags did not reset after unsubscribe")
	}

	// Subsequent move still works via fast path.
	s.playPacketAction(q, makeMovePosPacket(9.5, -60, 80.5, 1), (*Server).handleMove)
	x, _, _, _, _, _ = q.Pos()
	if x != 9.5 {
		t.Fatalf("post-unhook move failed: x=%g", x)
	}
}

func TestMovementBatchParallelPreworkAndStampInvalidation(t *testing.T) {
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	s.gameRules["minecraft:locator_bar"] = "false"
	s.MaxPlayers = 64
	s.SimulationWorkers = 4
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	const n = 64
	players := make([]*Session, n)
	homes := make([][2]float64, n)
	w := s.dims[dimOverworld].w
	for i := range n {
		hx := 8.5 + float64((i%8)*32)
		hz := 8.5 + float64((i/8)*32)
		homes[i] = [2]float64{hx, hz}
		players[i] = newMovementParityPlayer(t, s, "Par"+string(rune('A'+i%26))+string(rune('0'+i/26)), hx, -60, hz, GameModeSurvival)
	}
	// Place a wall in front of player 5, cobweb for player 10, berry bush for player 15.
	w.SetBlock(world.Pos{X: int(math.Floor(homes[5][0])) + 1, Y: -60, Z: int(math.Floor(homes[5][1]))}, world.Stone)
	w.SetBlock(world.Pos{X: int(math.Floor(homes[5][0])) + 1, Y: -59, Z: int(math.Floor(homes[5][1]))}, world.Stone)
	w.SetBlock(world.Pos{X: int(math.Floor(homes[10][0])) + 1, Y: -60, Z: int(math.Floor(homes[10][1]))}, world.BlockStateMust("cobweb"))
	players[10].fallDistance = 8
	w.SetBlock(world.Pos{X: int(math.Floor(homes[15][0])) + 1, Y: -60, Z: int(math.Floor(homes[15][1]))}, mkBlockState(t, "sweet_berry_bush", map[string]string{"age": "2"}))
	players[15].fallDistance = 8

	// Clear all terrain caches so prepareMovementGroup fans out across workers.
	for _, q := range players {
		q.terrain = playerTerrain{}
	}

	// Hold simulation lock briefly so all 64 goroutines queue into one movement group!
	s.simulation.mu.Lock()
	var wg sync.WaitGroup
	wg.Add(n)
	for i := range n {
		i := i
		go func() {
			defer wg.Done()
			tx := homes[i][0] + 0.85
			if i == 5 {
				tx = homes[i][0] + 1.1 // into wall
			}
			s.playPacketAction(players[i], makeMovePosRotPacket(tx, -60, homes[i][1], float32(i), 0, 1), (*Server).handleMove)
		}()
	}
	// Wait briefly until at least half are queued in movementQueue, then release.
	q := &s.simulation.movement
	for range 10000 {
		q.mu.Lock()
		queued := 0
		for r := q.head; r != nil; r = r.next {
			queued++
		}
		q.mu.Unlock()
		if queued == n {
			break
		}
	}
	s.simulation.mu.Unlock()
	wg.Wait()

	// Verify exact outcomes: player 5 rejected, player 10 reset fall, player 15 hurt, others moved.
	if x, _, _, _, _, _ := players[5].Pos(); x != homes[5][0] {
		t.Fatalf("player 5 wall collision missed after parallel prep: x=%g want %g", x, homes[5][0])
	}
	if players[10].fallDistance != 0 {
		t.Fatalf("player 10 cobweb fall reset missed: %g", players[10].fallDistance)
	}
	if players[15].health >= 20 || players[15].fallDistance != 0 {
		t.Fatalf("player 15 berry bush missed: health=%g fall=%g", players[15].health, players[15].fallDistance)
	}
	for i := range n {
		if i == 5 {
			continue
		}
		if x, _, _, _, _, _ := players[i].Pos(); x != homes[i][0]+0.85 {
			t.Fatalf("player %d did not commit: x=%g want %g", i, x, homes[i][0]+0.85)
		}
	}

	// Verify mid-group block mutation invalidates pre-prepared terrain stamp!
	// Place a wall for player 20 inside a hook triggered by player 19 in the same batch.
	wallPos := world.Pos{X: int(math.Floor(homes[20][0])) + 1, Y: -60, Z: int(math.Floor(homes[20][1]))}
	wallPos2 := world.Pos{X: int(math.Floor(homes[20][0])) + 1, Y: -59, Z: int(math.Floor(homes[20][1]))}
	players[20].setPos(homes[20][0], -60, homes[20][1], 0, 0, true)
	players[20].terrain = playerTerrain{}
	unhook := s.hooks.OnMove(context.Background(), 0, func(_ context.Context, m *plugin.Move) bool {
		if m.ID == players[19].ID() {
			w.SetBlock(wallPos, world.Stone)
			w.SetBlock(wallPos2, world.Stone)
		}
		return true
	})
	defer unhook()

	// Submit player 19 then player 20 in one group (pre-work sees air at wallPos, then player 19 places stone!).
	r1 := &movementRequest{session: players[19], packet: makeMovePosPacket(homes[19][0]+0.2, -60, homes[19][1], 1), handle: (*Server).handleMove}
	r2 := &movementRequest{session: players[20], packet: makeMovePosPacket(homes[20][0]+1.1, -60, homes[20][1], 1), handle: (*Server).handleMove}
	s.simulationAction(func() {
		s.prepareMovementGroup([]*movementRequest{r1, r2})
		s.simulationStepPacketOwned(r1.session, r1.session, r1.packet, r1.handle)
		s.simulationStepPacketOwned(r2.session, r2.session, r2.packet, r2.handle)
	})
	if x, _, _, _, _, _ := players[20].Pos(); x != homes[20][0] {
		t.Fatalf("mid-batch wall placement did not invalidate pre-prepared terrain: x=%g want %g", x, homes[20][0])
	}
}

func TestMovementBatchColdChunkNeverSpeculates(t *testing.T) {
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	provider := &scheduledPolicyProvider{}
	pw := world.NewProvided(nil, 4, provider)
	t.Cleanup(func() {
		pw.Stop()
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := newMovementParityPlayer(t, s, "Cold", 0.5, 100, 0.5, GameModeSurvival)
	coldDim := &dimension{name: "test:cold", w: pw}
	q.dim.Store(coldDim)
	q.terrain = playerTerrain{}

	req := &movementRequest{
		session: q,
		packet:  makeMovePosRotPacket(0.8, 100, 0.5, 0, 0, 1),
		handle:  (*Server).handleMove,
	}
	s.simulationAction(func() {
		s.prepareMovementGroup([]*movementRequest{req})
	})
	if provider.calls.Load() != 0 {
		t.Fatalf("prepareMovementGroup speculated into cold chunks: %d provider calls", provider.calls.Load())
	}
}
