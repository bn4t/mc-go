package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"runtime/pprof"
	"testing"
	"time"

	"mc-go/internal/world"
)

func runJoinShutdownTrial(t *testing.T, n, distance, gap, parallel int, joinCPU, shutdownCPU string) (joinElapsed, viewsElapsed, shutdownElapsed time.Duration) {
	t.Helper()
	s := New("127.0.0.1:0")
	s.ViewDistance, s.SimulationDistance, s.MaxPlayers = distance, distance, n
	s.GameMode = GameModeCreative
	clients := make([]*capacityClient, n)
	grid, ok := newCapacityGrid(n, 0, gap, distance)
	if !ok {
		t.Fatalf("newCapacityGrid(%d, 0, %d, %d) failed", n, gap, distance)
	}
	s.savedPlayers = make(map[string]playerPersist, n)
	for i := range n {
		group, x, z := grid.home(i)
		c := &capacityClient{view: distance, name: fmt.Sprintf("Join%05d", i), x: x, z: z, group: group, ready: make(chan struct{})}
		clients[i] = c
		saved := playerPersist{
			UUID:          offlineUUID(c.name),
			Health:        20,
			Food:          20,
			Saturation:    5,
			Dim:           dimOverworld,
			X:             float64(c.x) + .5,
			Y:             -60,
			Z:             float64(c.z) + .5,
			PositionSaved: true,
			GameMode:      int32(GameModeCreative),
			GameModeSaved: true,
		}
		saved.Inv[slotHotbarStart] = ItemStack{ID: world.ItemIDs["stone"], Count: 64}
		s.savedPlayers[c.name] = saved
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	run := &capacityTCPRun{
		s: s, clients: clients, ctx: ctx, cancel: cancel,
		failed: make(chan error, 1), served: make(chan error, 1),
		ln: ln, gap: gap, distance: distance,
	}
	go func() { run.served <- s.Serve(capacityWriteListener{ln}) }()

	var joinProfFile *os.File
	if joinCPU != "" {
		joinProfFile, err = os.Create(joinCPU)
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.StartCPUProfile(joinProfFile); err != nil {
			_ = joinProfFile.Close()
			t.Fatal(err)
		}
	}
	joinStart := time.Now()
	run.join(t, parallel)
	viewsElapsed = time.Since(joinStart)
	joinElapsed = viewsElapsed
	if joinProfFile != nil {
		pprof.StopCPUProfile()
		_ = joinProfFile.Close()
	}

	var shutProfFile *os.File
	if shutdownCPU != "" {
		shutProfFile, err = os.Create(shutdownCPU)
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.StartCPUProfile(shutProfFile); err != nil {
			_ = shutProfFile.Close()
			t.Fatal(err)
		}
	}
	shutdownStart := time.Now()
	run.cancel()
	run.s.Stop()
	for _, c := range run.clients {
		if c.conn != nil {
			_ = c.conn.Close()
		}
	}
	run.senders.Wait()
	run.readers.Wait()
	_ = run.ln.Close()
	shutdownElapsed = time.Since(shutdownStart)
	if shutProfFile != nil {
		pprof.StopCPUProfile()
		_ = shutProfFile.Close()
	}

	select {
	case err := <-run.served:
		if err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Error("listener failed to retire")
	}
	if pending := run.s.pendingJava.Load(); pending != 0 {
		t.Errorf("%d pending Java sockets after shutdown", pending)
	}
	if left := run.s.OnlineCount(); left != 0 {
		t.Errorf("%d players after shutdown", left)
	}
	return joinElapsed, viewsElapsed, shutdownElapsed
}

func TestJoinShutdownProfile(t *testing.T) {
	if os.Getenv("MCGO_JOIN_SHUTDOWN_PROFILE") == "" {
		t.Skip("set MCGO_JOIN_SHUTDOWN_PROFILE=1 to run 1000-player join/shutdown profile")
	}
	n := capacityTCPSetting(t, "MCGO_JOIN_SHUTDOWN_PLAYERS", 1000, 2, 16384)
	view := capacityTCPSetting(t, "MCGO_JOIN_SHUTDOWN_VIEW", 2, 2, 16)
	joiners := capacityTCPSetting(t, "MCGO_JOIN_SHUTDOWN_JOINERS", 8, 1, 128)
	joinProf := os.Getenv("MCGO_JOIN_CPU")
	shutProf := os.Getenv("MCGO_SHUTDOWN_CPU")
	_, views, shut := runJoinShutdownTrial(t, n, view, 16, joiners, joinProf, shutProf)
	t.Logf("SUMMARY players=%d view=%d joiners=%d join+views=%s shutdown=%s", n, view, joiners, views, shut)
}

func TestJoinShutdownRememberedAliasParity(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)

	ref := make(map[string]playerPersist)
	s.savedPlayers = make(map[string]playerPersist)

	for i := range 32 {
		name := fmt.Sprintf("AliasP%02d", i)
		uuid := offlineUUID(name)
		p := playerPersist{UUID: uuid, Health: float32(i + 1), Food: 20}
		s.savedPlayers[name] = p
		ref[name] = p
		if i%3 == 0 {
			s.savedPlayers[DashUUID(uuid)] = p
			ref[DashUUID(uuid)] = p
		}
		if i%5 == 0 {
			// Legacy zero-UUID entry resolved via offlineUUID(alias).
			legacy := playerPersist{Health: 3}
			legacyName := fmt.Sprintf("Legacy%02d", i)
			s.savedPlayers[legacyName] = legacy
			ref[legacyName] = legacy
		}
	}

	// Update through rememberPlayerLocked, including external direct mutation
	// between calls to verify automatic index rebuild.
	s.savedPlayersMu.Lock()
	for i := range 16 {
		name := fmt.Sprintf("AliasP%02d", i)
		uuid := offlineUUID(name)
		updated := playerPersist{UUID: uuid, Health: 19.5, Food: int32(i)}
		s.rememberPlayerLocked(name, updated)
		ref = normalizeRememberedPlayers(ref, map[string]playerPersist{name: updated})
		if i == 7 {
			// External alias inserted directly into s.savedPlayers.
			extra := playerPersist{UUID: offlineUUID("AliasP09"), Health: 4}
			s.savedPlayers["Renamed09"] = extra
			ref["Renamed09"] = extra
		}
	}
	// Update a legacy zero-UUID entry via its offline UUID.
	legacyUpdate := playerPersist{UUID: offlineUUID("Legacy00"), Health: 17, Food: 15}
	s.rememberPlayerLocked("Legacy00", legacyUpdate)
	ref = normalizeRememberedPlayers(ref, map[string]playerPersist{"Legacy00": legacyUpdate})
	// Record an entry with zero UUID (must not touch other keys).
	zeroUpdate := playerPersist{Health: 9}
	s.rememberPlayerLocked("ZeroKey", zeroUpdate)
	ref = normalizeRememberedPlayers(ref, map[string]playerPersist{"ZeroKey": zeroUpdate})
	got := make(map[string]playerPersist, len(s.savedPlayers))
	for k, v := range s.savedPlayers {
		got[k] = v
	}
	s.savedPlayersMu.Unlock()

	if !reflect.DeepEqual(got, ref) {
		t.Fatalf("indexed rememberPlayerLocked diverged from normalizeRememberedPlayers (got %d keys, ref %d keys)", len(got), len(ref))
	}
}

func TestJoinShutdownCommandTreeCacheParity(t *testing.T) {
	s := simulationTestServer(t)

	readCmdBody := func(proto int32, level int) []byte {
		t.Helper()
		sess := entityViewer(t, s, proto, fmt.Sprintf("Cmd%d_%d", proto, level))
		if level > 0 {
			s.SetOpLevel(sess.getName(), level)
		}
		if err := s.sendCommands(sess); err != nil {
			t.Fatalf("sendCommands(proto=%d, level=%d): %v", proto, level, err)
		}
		pkts := entityPackets(t, sess)
		if len(pkts) != 1 || pkts[0].id != sess.ids().PlayCommands {
			t.Fatalf("got %d packets, want 1 PlayCommands", len(pkts))
		}
		return pkts[0].data
	}

	for _, proto := range []int32{ProtocolVersion, 775} {
		for _, level := range []int{0, 2, 3, 4} {
			first := readCmdBody(proto, level)
			second := readCmdBody(proto, level)
			if !bytes.Equal(first, second) {
				t.Fatalf("cached PlayCommands mismatch for proto=%d level=%d", proto, level)
			}
			// Compare against a fresh uncached Server.
			fresh := simulationTestServer(t)
			freshSess := entityViewer(t, fresh, proto, fmt.Sprintf("Fresh%d_%d", proto, level))
			if level > 0 {
				fresh.SetOpLevel(freshSess.getName(), level)
			}
			if err := fresh.sendCommands(freshSess); err != nil {
				t.Fatal(err)
			}
			want := entityPackets(t, freshSess)[0].data
			if !bytes.Equal(second, want) {
				t.Fatalf("cached PlayCommands differs from uncached build for proto=%d level=%d", proto, level)
			}
		}
	}

	// Dynamic command registration and cancellation must invalidate the cache.
	baseline := readCmdBody(ProtocolVersion, 2)
	ctx, cancel := context.WithCancel(context.Background())
	unsub := s.commands.RegisterContext(ctx, "slice8_dynamic_cmd", func(string, []string) string { return "ok" })
	withCmd := readCmdBody(ProtocolVersion, 2)
	if bytes.Equal(baseline, withCmd) {
		t.Fatal("command cache did not invalidate on dynamic RegisterContext")
	}
	if !bytes.Contains(withCmd, []byte("slice8_dynamic_cmd")) {
		t.Fatal("updated PlayCommands missing registered command")
	}
	unsub()
	cancel()
	afterRemove := readCmdBody(ProtocolVersion, 2)
	if !bytes.Equal(baseline, afterRemove) {
		t.Fatal("command cache did not restore baseline after command removal")
	}
}

func TestJoinShutdownBroadcastPreEncodeParity(t *testing.T) {
	s := simulationTestServer(t)
	v1 := entityViewer(t, s, ProtocolVersion, "ChatV1")
	v2 := entityViewer(t, s, ProtocolVersion, "ChatV2")
	hidden := entityViewer(t, s, ProtocolVersion, "ChatHidden")
	hidden.infoMu.Lock()
	hidden.info.ChatVisibility = chatVisibilityHidden
	hidden.infoMu.Unlock()

	msg := component{color: "yellow", translate: "multiplayer.player.joined", with: []any{literal("ChatV1")}}
	want := systemChatBody(msg)

	s.simulationAction(func() {
		s.broadcastSystemChatComponentExcept(v1, msg)
	})
	if pkts := entityPackets(t, v1); len(pkts) != 0 {
		t.Fatalf("excluded sender received %d packets", len(pkts))
	}
	if pkts := entityPackets(t, hidden); len(pkts) != 0 {
		t.Fatalf("hidden-chat viewer received %d packets", len(pkts))
	}
	pkts := entityPackets(t, v2)
	if len(pkts) != 1 || pkts[0].id != v2.ids().PlaySystemChatCB || !bytes.Equal(pkts[0].data, want) {
		t.Fatalf("v2 got %+v, want exact systemChatBody", pkts)
	}

	leaveMsg := component{color: "yellow", translate: "multiplayer.player.left", with: []any{literal("ChatV1")}}
	wantLeave := systemChatBody(leaveMsg)
	s.simulationAction(func() {
		s.broadcastSystemChatComponent(leaveMsg)
	})
	for _, viewer := range []*Session{v1, v2} {
		got := entityPackets(t, viewer)
		if len(got) != 1 || got[0].id != viewer.ids().PlaySystemChatCB || !bytes.Equal(got[0].data, wantLeave) {
			t.Fatalf("%s got %+v, want exact leave body", viewer.getName(), got)
		}
	}
}

func TestJoinShutdownPlayerInfoLifecycleAndSupersedeParity(t *testing.T) {
	s := simulationTestServer(t)
	s.MaxPlayers = 32

	makeSession := func(name string, uuid [16]byte) *Session {
		t.Helper()
		sess, _ := outboundPipe(t, s, false)
		sess.playerRecord.java, sess.playerRecord.core = sess, s
		sess.setIdentity(name, uuid)
		sess.teleportNext.Store(1)
		sess.teleportAck.Store(-1)
		sess.state.Store(StatePlay)
		sess.spawned.Store(true)
		s.track(sess)
		return sess
	}

	// Join in reverse alphabetical order to verify admissionRevision order (not name order).
	names := []string{"Zeta", "Mike", "Alpha"}
	sessions := make([]*Session, len(names))
	for i, name := range names {
		sess := makeSession(name, offlineUUID(name))
		sessions[i] = sess
		s.simulationAction(func() {
			if err := s.reservePlayerOwned(t.Context(), &sess.playerRecord); err != nil {
				t.Fatalf("reserve %s: %v", name, err)
			}
			s.commitPlayerAdmissionOwned(&sess.playerRecord)
		})
	}

	// Conflicting name with different UUID must be rejected.
	badName := makeSession("Alpha", offlineUUID("OtherUUID"))
	s.simulationAction(func() {
		if err := s.reservePlayerOwned(t.Context(), &badName.playerRecord); err == nil {
			t.Fatal("accepted duplicate name with different UUID")
		}
	})
	s.simulationAction(func() { s.untrack(badName) })

	// Conflicting UUID with different name must be rejected.
	badUUID := makeSession("DifferentName", offlineUUID("Alpha"))
	s.simulationAction(func() {
		if err := s.reservePlayerOwned(t.Context(), &badUUID.playerRecord); err == nil {
			t.Fatal("accepted duplicate UUID with different name")
		}
	})
	s.simulationAction(func() { s.untrack(badUUID) })

	// othersEntries for a new 776 joiner must preserve exact admission order: Zeta, Mike, Alpha.
	joiner := makeSession("Newcomer", offlineUUID("Newcomer"))
	var gotNames []string
	s.simulationAction(func() {
		for _, e := range s.othersEntries(joiner) {
			gotNames = append(gotNames, e.name)
		}
	})
	if !reflect.DeepEqual(gotNames, names) {
		t.Fatalf("othersEntries order = %v, want admission order %v", gotNames, names)
	}
	s.simulationAction(func() { s.untrack(joiner) })

	// Exact-profile Java replacement must retire old session and mark it persistenceSuperseded.
	repl := makeSession("Mike", offlineUUID("Mike"))
	s.simulationAction(func() {
		if err := s.reservePlayerOwned(t.Context(), &repl.playerRecord); err != nil {
			t.Fatalf("exact-profile replacement reserve failed: %v", err)
		}
		// Before replacement, othersEntries must omit old Mike.
		var beforeNames []string
		for _, e := range s.othersEntries(repl) {
			beforeNames = append(beforeNames, e.name)
		}
		if !reflect.DeepEqual(beforeNames, []string{"Zeta", "Alpha"}) {
			t.Fatalf("replacement othersEntries = %v, want [Zeta Alpha]", beforeNames)
		}
		s.replacePlayersOwned(&repl.playerRecord)
		s.commitPlayerAdmissionOwned(&repl.playerRecord)
	})
	if !sessions[1].replacement || !sessions[1].persistenceSuperseded {
		t.Fatalf("old Mike flags replacement=%v superseded=%v, want both true", sessions[1].replacement, sessions[1].persistenceSuperseded)
	}

	// Verify findPlayerByNameOwned returns the replacement and nil after untrack.
	s.simulationAction(func() {
		if got := s.findPlayerByNameOwned("Mike"); got != &repl.playerRecord {
			t.Fatalf("findPlayerByNameOwned(Mike) = %v, want replacement", got)
		}
		for _, sess := range []*Session{sessions[0], sessions[1], sessions[2], repl} {
			s.untrack(sess)
		}
		if got := s.findPlayerByNameOwned("Mike"); got != nil {
			t.Fatalf("findPlayerByNameOwned(Mike) after untrack = %v, want nil", got)
		}
		if len(s.joinShutdown.admittedPlayers) != 0 || len(s.joinShutdown.admittedSessionsByUUID) != 0 {
			t.Fatalf("retained lifecycle indexes after untrack: admitted=%d sessionsByUUID=%d",
				len(s.joinShutdown.admittedPlayers), len(s.joinShutdown.admittedSessionsByUUID))
		}
	})
}

func TestJoinShutdownSpatialEntitySpawnRemoveAndEquipmentParity(t *testing.T) {
	s := simulationTestServer(t)
	s.ViewDistance = 2

	near := entityViewer(t, s, ProtocolVersion, "NearViewer")
	far := entityViewer(t, s, ProtocolVersion, "FarViewer")
	target := entityViewer(t, s, ProtocolVersion, "TargetPlayer")
	near.setPos(0.5, -60, 0.5, 0, 0, true)
	target.setPos(8.5, -60, 0.5, 0, 0, true)
	far.setPos(256.5, -60, 256.5, 0, 0, true)

	// Mark target's chunk delivered on near and far so range alone gates pairing.
	for _, v := range []*Session{near, far} {
		v.sentMu.Lock()
		if v.sent == nil {
			v.sent = make(map[[2]int]bool)
		}
		v.setDeliveredLocked([2]int{0, 0}, true)
		v.sentMu.Unlock()
	}

	s.simulationAction(func() {
		ent, ok := s.entities.Get(target.entityID.Load())
		if !ok {
			t.Fatal("missing target entity")
		}
		ent.X, ent.Y, ent.Z = 8.5, -60, 0.5
		if live, ok := s.entities.GetPtr(ent.ID); ok {
			live.X, live.Y, live.Z = 8.5, -60, 0.5
		}
		s.broadcastEntitySpawn(target, ent)
		if !near.tracksEntity(ent.ID) {
			t.Fatal("near viewer did not pair on broadcastEntitySpawn")
		}
		if far.tracksEntity(ent.ID) {
			t.Fatal("far viewer paired on broadcastEntitySpawn")
		}
		// Drain spawn packets, then test equipment broadcast and entity removal.
		_ = entityPackets(t, near)
		_ = entityPackets(t, far)
		target.invMu.Lock()
		target.inv[slotHotbarStart] = ItemStack{ID: world.ItemIDs["stone"], Count: 1}
		target.invMu.Unlock()
		s.publishPlayerEquipment(target, false)
		if pkts := entityPackets(t, near); len(pkts) != 1 || pkts[0].id != near.ids().PlaySetEquipment {
			t.Fatalf("near equipment packets = %v, want 1 PlaySetEquipment", pkts)
		}
		if pkts := entityPackets(t, far); len(pkts) != 0 {
			t.Fatalf("far viewer received %d equipment packets", len(pkts))
		}

		s.broadcastEntityRemoveIn(dimOverworld, target, []int32{ent.ID})
		if near.tracksEntity(ent.ID) {
			t.Fatal("near viewer still tracks entity after broadcastEntityRemoveIn")
		}
		if pkts := entityPackets(t, near); len(pkts) != 1 || pkts[0].id != near.ids().PlayRemoveEntity {
			t.Fatalf("near remove packets = %v, want 1 PlayRemoveEntity", pkts)
		}
		if pkts := entityPackets(t, far); len(pkts) != 0 {
			t.Fatalf("far viewer received %d remove packets", len(pkts))
		}
	})
}

func TestJoinShutdownColumnFactsFusedWarmupParity(t *testing.T) {
	s := joinPrepTestServer(t, func(p world.Pos) world.Block {
		if p.Y == -16 {
			return world.Stone
		}
		if p.Y == -15 {
			return world.Grass
		}
		return world.Air
	})
	d := s.dims[dimOverworld]
	ck := [2]int{2, -3}
	s.simulationAction(func() {
		// Simulate a neighbor light halo having already initialized nonEmptyCnt
		// and skyTops before facts preparation runs for this column.
		d.lightMu.Lock()
		if d.nonEmptyCnt == nil {
			d.nonEmptyCnt = make(map[[2]int]map[int]int)
		}
		if d.skyTops == nil {
			d.skyTops = make(map[[2]int]*[256]int32)
		}
		sentinelCounts := map[int]int{0: 512, 1: 0}
		var sentinelTops [256]int32
		for i := range sentinelTops {
			sentinelTops[i] = -15
		}
		d.nonEmptyCnt[ck] = sentinelCounts
		d.skyTops[ck] = &sentinelTops
		d.lightMu.Unlock()

		s.prepareColumnFactsOwned(d, ck[0], ck[1])

		s.randMu.Lock()
		col := s.randColumns[randColumnKey{dim: d.name, x: ck[0], z: ck[1]}]
		firstCold, _ := nextSectionWithFlag(col, 0, d.sections(), 0, true)
		sec0Flags := col.flags(0)
		sec1Flags := col.flags(1)
		s.randMu.Unlock()

		if firstCold != d.sections() {
			t.Fatalf("prepareColumnFactsOwned left cold sections starting at %d", firstCold)
		}
		if sec0Flags&(secFlagsKnown|secTickable|secOpaque) != (secFlagsKnown | secTickable | secOpaque) {
			t.Fatalf("section 0 flags = %#x, want known|tickable|opaque", sec0Flags)
		}
		if sec1Flags != secFlagsKnown {
			t.Fatalf("air section 1 flags = %#x, want secFlagsKnown only", sec1Flags)
		}
	})
}

func TestJoinShutdownCleanDisconnectAndRetirement(t *testing.T) {
	const n = 32
	s := New("127.0.0.1:0")
	s.ViewDistance, s.SimulationDistance, s.MaxPlayers = 2, 2, n
	s.GameMode = GameModeCreative
	clients := make([]*capacityClient, n)
	grid, ok := newCapacityGrid(n, 0, 16, 2)
	if !ok {
		t.Fatal("newCapacityGrid failed")
	}
	s.savedPlayers = make(map[string]playerPersist, n)
	for i := range n {
		group, x, z := grid.home(i)
		c := &capacityClient{view: 2, name: fmt.Sprintf("Clean%03d", i), x: x, z: z, group: group, ready: make(chan struct{})}
		clients[i] = c
		saved := playerPersist{
			UUID: offlineUUID(c.name), Health: 20, Food: 20, Saturation: 5,
			Dim: dimOverworld, X: float64(c.x) + .5, Y: -60, Z: float64(c.z) + .5,
			PositionSaved: true, GameMode: int32(GameModeCreative), GameModeSaved: true,
		}
		s.savedPlayers[c.name] = saved
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	run := &capacityTCPRun{
		s: s, clients: clients, ctx: ctx, cancel: cancel,
		failed: make(chan error, 1), served: make(chan error, 1),
		ln: ln, gap: 16, distance: 2,
	}
	go func() { run.served <- s.Serve(capacityWriteListener{ln}) }()
	run.join(t, 4)

	run.cancel()
	s.Stop()
	for _, c := range clients {
		if c.conn != nil {
			_ = c.conn.Close()
		}
	}
	run.readers.Wait()
	_ = ln.Close()

	if pending := s.pendingJava.Load(); pending != 0 {
		t.Fatalf("pendingJava = %d, want 0", pending)
	}
	if online := s.OnlineCount(); online != 0 {
		t.Fatalf("OnlineCount = %d, want 0", online)
	}
	s.playersMu.RLock()
	remainingPlayers := len(s.players)
	s.playersMu.RUnlock()
	if remainingPlayers != 0 {
		t.Fatalf("remaining s.players = %d, want 0", remainingPlayers)
	}
	if len(s.joinShutdown.admittedPlayers) != 0 || len(s.joinShutdown.admittedSessionsByUUID) != 0 {
		t.Fatalf("retained indexes after shutdown: admitted=%d sessions=%d",
			len(s.joinShutdown.admittedPlayers), len(s.joinShutdown.admittedSessionsByUUID))
	}
	leaveID, _ := CustomStatID("leave_game")
	leaveKey := statPersistKey(statKey{statCustom, leaveID})
	s.savedPlayersMu.Lock()
	for _, c := range clients {
		saved, ok := s.savedPlayers[c.name]
		if !ok || saved.Stats[leaveKey] != 1 {
			t.Fatalf("player %s missing disconnect save or leave_game stat: ok=%v stats=%v", c.name, ok, saved.Stats)
		}
	}
	s.savedPlayersMu.Unlock()
}

// Microbenchmarks isolating the 1,000-player join & shutdown hotspots.

func BenchmarkRememberPlayer1000(b *testing.B) {
	const n = 1000
	names := make([]string, n)
	persists := make([]playerPersist, n)
	for i := range n {
		names[i] = fmt.Sprintf("Bench%04d", i)
		persists[i] = playerPersist{
			UUID:          offlineUUID(names[i]),
			Health:        20,
			Food:          20,
			Dim:           dimOverworld,
			PositionSaved: true,
		}
	}

	b.Run("indexed", func(b *testing.B) {
		s := New("unused")
		defer s.Stop()
		s.savedPlayers = make(map[string]playerPersist, n)
		for i := range n {
			s.savedPlayers[names[i]] = persists[i]
		}
		s.savedPlayersMu.Lock()
		s.rememberPlayerLocked(names[0], persists[0]) // warm index once
		s.savedPlayersMu.Unlock()
		b.ResetTimer()
		for i := range b.N {
			idx := i % n
			s.savedPlayersMu.Lock()
			s.rememberPlayerLocked(names[idx], persists[idx])
			s.savedPlayersMu.Unlock()
		}
	})

	b.Run("unindexed_normalize", func(b *testing.B) {
		m := make(map[string]playerPersist, n)
		for i := range n {
			m[names[i]] = persists[i]
		}
		b.ResetTimer()
		for i := range b.N {
			idx := i % n
			m = normalizeRememberedPlayers(m, map[string]playerPersist{names[idx]: persists[idx]})
		}
	})
}

func BenchmarkSendCommands1000(b *testing.B) {
	s := New("unused")
	defer s.Stop()
	sess := &Session{server: s, ver: LatestVersion()}
	sess.initOutbound()
	sess.state.Store(StatePlay)
	// Drain sendCh between calls so outbound budget never overflows.
	drain := func() {
		for {
			select {
			case pkt := <-sess.sendCh:
				sess.retireOutbound(pkt)
			default:
				return
			}
		}
	}
	b.Run("cached", func(b *testing.B) {
		_ = s.sendCommands(sess)
		drain()
		b.ResetTimer()
		for range b.N {
			if err := s.sendCommands(sess); err != nil {
				b.Fatal(err)
			}
			drain()
		}
	})
	b.Run("uncached", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			s.joinShutdown.cmdMu.Lock()
			s.joinShutdown.cmdCache = nil
			s.joinShutdown.cmdMu.Unlock()
			if err := s.sendCommands(sess); err != nil {
				b.Fatal(err)
			}
			drain()
		}
	})
}

func BenchmarkSendPlayerInfo1000(b *testing.B) {
	const n = 1000
	s := New("unused")
	defer s.Stop()
	s.MaxPlayers = n + 10
	for i := range n {
		name := fmt.Sprintf("Tab%04d", i)
		sess := &Session{id: int64(i + 1), server: s, ver: LatestVersion(), done: make(chan struct{})}
		sess.playerRecord.java, sess.playerRecord.core = sess, s
		sess.setIdentity(name, offlineUUID(name))
		sess.initOutbound()
		sess.state.Store(StatePlay)
		sess.spawned.Store(true)
		if err := s.reservePlayerOwned(context.Background(), &sess.playerRecord); err != nil {
			b.Fatal(err)
		}
		s.commitPlayerAdmissionOwned(&sess.playerRecord)
	}
	joiner := &Session{id: n + 1, server: s, ver: LatestVersion(), done: make(chan struct{})}
	joiner.playerRecord.java, joiner.playerRecord.core = joiner, s
	joiner.setIdentity("NewJoiner", offlineUUID("NewJoiner"))
	joiner.initOutbound()
	joiner.state.Store(StatePlay)

	b.Run("admission_ordered", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			others := s.othersEntries(joiner)
			body := encodePlayerInfoAdd(others)
			if len(body) == 0 {
				b.Fatal("empty body")
			}
		}
	})

	b.Run("fallback_double_sort", func(b *testing.B) {
		// Force fallback path (simulating pre-Slice-8 activePlayersOwned + sort.SliceStable).
		s.playersMu.Lock()
		savedIndexed := s.joinShutdown.playersIndexed
		s.joinShutdown.playersIndexed = -1
		s.playersMu.Unlock()
		defer func() {
			s.playersMu.Lock()
			s.joinShutdown.playersIndexed = savedIndexed
			s.playersMu.Unlock()
		}()
		b.ResetTimer()
		for range b.N {
			others := s.othersEntries(joiner)
			body := encodePlayerInfoAdd(others)
			if len(body) == 0 {
				b.Fatal("empty body")
			}
		}
	})
}

func BenchmarkBroadcastSystemChat1000(b *testing.B) {
	const n = 1000
	s := New("unused")
	defer s.Stop()
	sessions := make([]*Session, n)
	for i := range n {
		sess := &Session{id: int64(i + 1), server: s, ver: LatestVersion(), done: make(chan struct{})}
		sess.playerRecord.java, sess.playerRecord.core = sess, s
		sess.setIdentity(fmt.Sprintf("Chat%04d", i), offlineUUID(fmt.Sprintf("Chat%04d", i)))
		sess.initOutbound()
		sess.outPacketLimit = 1 << 20
		sess.outByteLimit = 1 << 30
		sess.state.Store(StatePlay)
		s.track(sess)
		sessions[i] = sess
	}
	msg := component{color: "yellow", translate: "multiplayer.player.joined", with: []any{literal("Newcomer")}}
	drainAll := func() {
		for _, sess := range sessions {
			for {
				select {
				case pkt := <-sess.sendCh:
					sess.retireOutbound(pkt)
				default:
					goto next
				}
			}
		next:
		}
	}

	b.Run("pre_encoded", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			s.broadcastSystemChatComponentExcept(nil, msg)
			b.StopTimer()
			drainAll()
			b.StartTimer()
		}
	})

	b.Run("per_receiver_encode", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			s.sessions.Range(func(_, v any) bool {
				sess := v.(*Session)
				if sess.state.Load() == StatePlay {
					s.sendSystemChatComponent(sess, msg)
				}
				return true
			})
			b.StopTimer()
			drainAll()
			b.StartTimer()
		}
	})
}

func BenchmarkLifecycleReserveReplaceSupersede1000(b *testing.B) {
	const n = 1000
	s := New("unused")
	defer s.Stop()
	s.MaxPlayers = n + 10
	for i := range n {
		name := fmt.Sprintf("Life%04d", i)
		sess := &Session{id: int64(i + 1), server: s, ver: LatestVersion(), done: make(chan struct{})}
		sess.playerRecord.java, sess.playerRecord.core = sess, s
		sess.setIdentity(name, offlineUUID(name))
		sess.initOutbound()
		sess.state.Store(StatePlay)
		sess.spawned.Store(true)
		s.track(sess)
		if err := s.reservePlayerOwned(context.Background(), &sess.playerRecord); err != nil {
			b.Fatal(err)
		}
		s.commitPlayerAdmissionOwned(&sess.playerRecord)
	}
	probe := &Session{id: n + 1, server: s, ver: LatestVersion(), done: make(chan struct{})}
	probe.playerRecord.java, probe.playerRecord.core = probe, s
	probe.setIdentity("ProbePlayer", offlineUUID("ProbePlayer"))
	b.ResetTimer()
	for range b.N {
		s.playersMu.RLock()
		conflict := s.hasPlayerConflictLocked(&probe.playerRecord, probe.playerRecord.profile())
		s.playersMu.RUnlock()
		if conflict {
			b.Fatal("unexpected conflict")
		}
		s.replacePlayersOwned(&probe.playerRecord)
		s.supersedePlayerSavesOwned(&probe.playerRecord)
	}
}
