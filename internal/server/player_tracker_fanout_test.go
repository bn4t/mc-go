package server

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func fanoutPlayer(t *testing.T, s *Server, proto int32, name string, x, z float64) (*Session, *Entity) {
	t.Helper()
	q := entityViewer(t, s, proto, name)
	q.active.Store(true)
	q.java, q.core = q, s
	q.setPos(x, -60, z, 0, 0, true)
	e, ok := s.entities.GetPtr(q.entityID.Load())
	if !ok {
		t.Fatalf("missing player entity for %s", name)
	}
	e.X, e.Y, e.Z = x, -60, z
	e.Grounded = true
	e.javaPlayer = q
	q.setEntityID(e.ID)
	s.latchSyncBaseline(e)
	e.SyncCount = 2
	// Pre-initialize equipment so unrelated equipment packets do not clutter
	// tracker ordering assertions unless a subtest modifies inventory.
	q.equipInit = true
	return q, e
}

func readVarIntID(t *testing.T, data []byte) int32 {
	t.Helper()
	id, _, err := protocol.ReadVarIntFromBytes(data)
	if err != nil {
		t.Fatalf("decode entity id: %v", err)
	}
	return id
}

func TestBatchedPlayerTrackerWireParity(t *testing.T) {
	type scenario struct {
		name     string
		bodyIDs  []int32
		extraMob int
		dupFirst bool
	}
	scenarios := []scenario{
		{name: "dense", bodyIDs: []int32{10, 11, 12, 13, 14, 15, 16, 17}},
		{name: "sparse_map_fallback", bodyIDs: []int32{10, 500_000, 1_200_000, 9_000_000, 25_000_000}},
		{name: "small_batch_many_tracked_mobs", bodyIDs: []int32{10, 11, 12}, extraMob: 80},
		{name: "duplicate_body_in_batch", bodyIDs: []int32{20, 21, 22, 23}, dupFirst: true},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			for _, workers := range []int{1, 2, 4, 0} {
				t.Run(fmt.Sprintf("workers%d", workers), func(t *testing.T) {
					serialSrv := simulationTestServer(t)
					batchSrv := simulationTestServer(t)
					batchSrv.SimulationWorkers = workers

					const viewerCount = 96
					serialViewers := make([]*Session, viewerCount)
					batchViewers := make([]*Session, viewerCount)
					for i := range viewerCount {
						proto := int32(776)
						if i%2 == 1 {
							proto = 775
						}
						name := fmt.Sprintf("V%03d", i)
						sv := entityViewer(t, serialSrv, proto, name)
						bv := entityViewer(t, batchSrv, proto, name)
						for j, body := range sc.bodyIDs {
							if (i+j)%3 != 0 {
								sv.setTracked(body, true)
								bv.setTracked(body, true)
							}
						}
						for m := range sc.extraMob {
							mobID := int32(100_000 + m)
							sv.setTracked(mobID, true)
							bv.setTracked(mobID, true)
						}
						switch i {
						case 0:
							sv.state.Store(StateLogin)
							bv.state.Store(StateLogin)
						case 1:
							sv.spawned.Store(false)
							bv.spawned.Store(false)
						case 2, 3, 4:
							sv.dim.Store(serialSrv.dims[dimNether])
							bv.dim.Store(batchSrv.dims[dimNether])
						}
						serialViewers[i] = sv
						batchViewers[i] = bv
					}

					var updates []pendingTrackedPlayerUpdate
					for j, body := range sc.bodyIDs {
						dim := dimOverworld
						if j == len(sc.bodyIDs)-1 {
							dim = dimNether
						}
						var u trackedPlayerUpdate
						var b protocol.Buffer
						b.VarInt(body)
						switch j % 4 {
						case 0: // pos+rot + head
							b.Short(int16(100 + j))
							b.Short(0)
							b.Short(int16(-50 - j))
							b.Byte(byte(20 + j))
							b.Byte(byte(5 + j))
							b.Bool(true)
							u.relative = b.Bytes()
							u.id = func(ids idSet) int32 { return ids.PlayMoveEntityPosRot }
							var hb protocol.Buffer
							hb.VarInt(body)
							hb.Byte(byte(30 + j))
							u.head = hb.Bytes()
						case 1: // pos only
							b.Short(int16(200 + j))
							b.Short(10)
							b.Short(0)
							b.Bool(true)
							u.relative = b.Bytes()
							u.id = func(ids idSet) int32 { return ids.PlayMoveEntityPos }
						case 2: // rot + head
							b.Byte(byte(40 + j))
							b.Byte(byte(10 + j))
							b.Bool(false)
							u.relative = b.Bytes()
							u.id = func(ids idSet) int32 { return ids.PlayMoveEntityRot }
							var hb protocol.Buffer
							hb.VarInt(body)
							hb.Byte(byte(50 + j))
							u.head = hb.Bytes()
						case 3: // head only
							b.Byte(byte(70 + j))
							u.head = b.Bytes()
						}
						updates = append(updates, pendingTrackedPlayerUpdate{body: body, dim: dim, u: u})
					}
					if sc.dupFirst {
						var hb protocol.Buffer
						hb.VarInt(sc.bodyIDs[0])
						hb.Byte(99)
						updates = append(updates, pendingTrackedPlayerUpdate{
							body: sc.bodyIDs[0],
							dim:  dimOverworld,
							u:    trackedPlayerUpdate{head: hb.Bytes()},
						})
					}

					for _, u := range updates {
						serialSrv.sendTrackedPlayerUpdate(u.body, u.dim, u.u)
						batchSrv.queueTrackedPlayerUpdate(u.body, u.dim, u.u)
					}
					batchSrv.flushTrackedPlayerBatch()

					for i := range viewerCount {
						got := entityPackets(t, batchViewers[i])
						want := entityPackets(t, serialViewers[i])
						if len(got) != len(want) {
							t.Fatalf("viewer %d: got %d packets, want %d", i, len(got), len(want))
						}
						for k := range want {
							if got[k].id != want[k].id || !bytes.Equal(got[k].data, want[k].data) {
								t.Fatalf("viewer %d pkt %d: got (%#x, %x) want (%#x, %x)",
									i, k, got[k].id, got[k].data, want[k].id, want[k].data)
							}
						}
						if batchViewers[i].outPackets != 0 || batchViewers[i].outBytes != 0 {
							t.Fatalf("viewer %d retained charge: packets=%d bytes=%d", i, batchViewers[i].outPackets, batchViewers[i].outBytes)
						}
					}

					if len(batchSrv.simulation.playerTrack.entries) != 0 {
						t.Fatal("entries not drained after flush")
					}
					for _, e := range batchSrv.simulation.playerTrack.entries[:cap(batchSrv.simulation.playerTrack.entries)] {
						if e.body != 0 || e.u.relative != nil || e.u.head != nil {
							t.Fatal("retained entry reference after flush")
						}
					}
					for idx, slot := range batchSrv.simulation.playerTrack.byBody {
						if slot != 0 {
							t.Fatalf("byBody[%d] = %d, want 0 after flush", idx, slot)
						}
					}
				})
			}
		})
	}
}

func TestBatchedPlayerTrackerBudgetAndDisconnectContainment(t *testing.T) {
	s := simulationTestServer(t)
	s.SimulationWorkers = 4

	const viewerCount = 80
	viewers := make([]*Session, viewerCount)
	bodies := []int32{101, 102, 103, 104}
	for i := range viewerCount {
		q := entityViewer(t, s, int32(775+i%2), fmt.Sprintf("Bud%03d", i))
		for _, body := range bodies {
			q.setTracked(body, true)
		}
		viewers[i] = q
	}
	// Viewer 0: tight packet budget (allows 3 packets out of 8, 4th overflows).
	viewers[0].outPacketLimit = 3
	// Viewer 1: tight byte budget (each packet charge is ~12B/4B; 20B fits 2 packets, 3rd overflows).
	viewers[1].outByteLimit = 20
	// Viewer 2: already terminal.
	viewers[2].outMu.Lock()
	viewers[2].outTerminal = true
	viewers[2].outMu.Unlock()
	// Viewer 3: already closed.
	viewers[3].closeQueue()

	for j, body := range bodies {
		var mb, hb protocol.Buffer
		mb.VarInt(body)
		mb.Short(int16(100 + j))
		mb.Short(0)
		mb.Short(0)
		mb.Byte(byte(j + 1))
		mb.Byte(0)
		mb.Bool(true)
		hb.VarInt(body)
		hb.Byte(byte(j + 10))
		s.queueTrackedPlayerUpdate(body, dimOverworld, trackedPlayerUpdate{
			relative: mb.Bytes(),
			id:       func(ids idSet) int32 { return ids.PlayMoveEntityPosRot },
			head:     hb.Bytes(),
		})
	}
	s.flushTrackedPlayerBatch()

	// Viewer 0: admitted 3 packets, closed on 4th.
	v0 := entityPackets(t, viewers[0])
	if len(v0) != 3 || !viewers[0].gone() {
		t.Fatalf("viewer 0: got %d packets gone=%t, want 3 / true", len(v0), viewers[0].gone())
	}
	if readVarIntID(t, v0[0].data) != 101 || readVarIntID(t, v0[1].data) != 101 || readVarIntID(t, v0[2].data) != 102 {
		t.Fatalf("viewer 0 wrong prefix order")
	}

	// Viewer 1: admitted 2 packets (101 move + 101 head = 12+4 = 16B <= 20B), closed on 3rd (102 move = 12B -> 28B > 20B).
	v1 := entityPackets(t, viewers[1])
	if len(v1) != 2 || !viewers[1].gone() {
		t.Fatalf("viewer 1: got %d packets gone=%t, want 2 / true", len(v1), viewers[1].gone())
	}

	// Viewer 2 & 3: zero packets admitted.
	if pkts := entityPackets(t, viewers[2]); len(pkts) != 0 {
		t.Fatalf("terminal viewer received %d packets", len(pkts))
	}
	if pkts := entityPackets(t, viewers[3]); len(pkts) != 0 {
		t.Fatalf("closed viewer received %d packets", len(pkts))
	}

	// Healthy viewers 4..79: all 8 packets in exact source order, still open, clean accounting.
	for i := 4; i < viewerCount; i++ {
		q := viewers[i]
		if q.gone() {
			t.Fatalf("healthy viewer %d was closed", i)
		}
		pkts := entityPackets(t, q)
		if len(pkts) != 8 {
			t.Fatalf("healthy viewer %d got %d packets, want 8", i, len(pkts))
		}
		ids := q.ids()
		for j, body := range bodies {
			mPkt, hPkt := pkts[2*j], pkts[2*j+1]
			if mPkt.id != ids.PlayMoveEntityPosRot || readVarIntID(t, mPkt.data) != body {
				t.Fatalf("viewer %d body %d bad move order", i, body)
			}
			if hPkt.id != ids.PlayRotateHead || readVarIntID(t, hPkt.data) != body {
				t.Fatalf("viewer %d body %d bad head order", i, body)
			}
		}
		if q.outPackets != 0 || q.outBytes != 0 {
			t.Fatalf("viewer %d retained charge: packets=%d bytes=%d", i, q.outPackets, q.outBytes)
		}
	}
}

func TestBatchedPlayerTrackerWithTrackingWrites(t *testing.T) {
	s := simulationTestServer(t)
	s.SimulationWorkers = 4
	s.TrackingWriteInterval = time.Millisecond
	s.trackingWrites.mu.Lock()
	s.trackingWrites.active = true
	s.trackingWrites.mu.Unlock()

	healthy, _ := outboundPipe(t, s, false)
	healthy.spawned.Store(true)
	healthy.dim.Store(s.dims[dimOverworld])
	s.sessions.Store(healthy.id, healthy)
	t.Cleanup(func() { s.sessions.Delete(healthy.id) })

	overflow, _ := outboundPipe(t, s, false)
	overflow.spawned.Store(true)
	overflow.dim.Store(s.dims[dimOverworld])
	overflow.outPacketLimit = outboundPageSize + 2
	s.sessions.Store(overflow.id, overflow)
	t.Cleanup(func() { s.sessions.Delete(overflow.id) })

	// Pre-fill overflow to within 3 packets of its limit via trackingWrites.
	idFill := overflow.ids().PlayRotateHead
	for range outboundPageSize - 1 {
		if err := overflow.write(idFill, []byte{1, 2}); err != nil {
			t.Fatal(err)
		}
	}

	bodies := []int32{201, 202, 203}
	for _, body := range bodies {
		healthy.setTracked(body, true)
		overflow.setTracked(body, true)
		var mb, hb protocol.Buffer
		mb.VarInt(body)
		mb.Short(16)
		mb.Short(0)
		mb.Short(0)
		mb.Bool(true)
		hb.VarInt(body)
		hb.Byte(7)
		s.queueTrackedPlayerUpdate(body, dimOverworld, trackedPlayerUpdate{
			relative: mb.Bytes(),
			id:       func(ids idSet) int32 { return ids.PlayMoveEntityPos },
			head:     hb.Bytes(),
		})
	}
	s.flushTrackedPlayerBatch()

	// Healthy peer deferred all 6 packets in trackingPending with a single schedule entry.
	healthy.outMu.Lock()
	hPending, hListed, hCh := len(healthy.trackingPending), healthy.trackingListed, len(healthy.sendCh)
	healthy.outMu.Unlock()
	if hPending != 6 || !hListed || hCh != 0 {
		t.Fatalf("healthy trackingWrites state: pending=%d listed=%t sendCh=%d, want 6/true/0", hPending, hListed, hCh)
	}
	// Overflow peer exceeded packet limit inside batch, discarding trackingPending cleanly.
	if !overflow.gone() {
		t.Fatal("overflow peer was not closed")
	}

	s.trackingWrites.publish(nil, true)
	pkts := entityPackets(t, healthy)
	if len(pkts) != 6 {
		t.Fatalf("healthy peer got %d packets after publish, want 6", len(pkts))
	}
	if healthy.outPackets != 0 || healthy.outBytes != 0 {
		t.Fatalf("healthy retained accounting: packets=%d bytes=%d", healthy.outPackets, healthy.outBytes)
	}
	// Drain overflow's already-published packets and confirm discarded tracking tail didn't leak charge.
	for len(overflow.sendCh) > 0 {
		overflow.retireOutbound(<-overflow.sendCh)
	}
	if overflow.outPackets != 0 || overflow.outBytes != 0 {
		t.Fatalf("overflow retained accounting after drain: packets=%d bytes=%d", overflow.outPackets, overflow.outBytes)
	}
}

type countingWriteConn struct {
	net.Conn
	writes atomic.Int64
}

func (c *countingWriteConn) Write(p []byte) (int, error) {
	c.writes.Add(1)
	return c.Conn.Write(p)
}

func TestWriteBatchCoalescesWriteGroup(t *testing.T) {
	s := New("unused")
	client, rawServer := net.Pipe()
	serverConn := &countingWriteConn{Conn: rawServer}
	sess := &Session{
		id: s.nextID.Add(1), server: s, conn: serverConn,
		done: make(chan struct{}), ver: LatestVersion(),
	}
	sess.initOutbound()
	sess.pw = protocol.NewWriter(serverConn)
	sess.state.Store(StatePlay)
	sess.wg.Add(1)
	go sess.writeLoop()
	t.Cleanup(func() {
		sess.closeQueue()
		_ = client.Close()
		sess.wg.Wait()
	})

	const total = 40
	ids := sess.ids()
	pkts := make([]sendPkt, total)
	for i := range total {
		var b protocol.Buffer
		b.VarInt(int32(500 + i/2))
		if i%2 == 0 {
			b.Short(32)
			b.Short(0)
			b.Short(0)
			b.Byte(byte(i))
			b.Byte(0)
			b.Bool(true)
			pkts[i] = sendPkt{id: ids.PlayMoveEntityPosRot, data: b.Bytes()}
		} else {
			b.Byte(byte(i))
			pkts[i] = sendPkt{id: ids.PlayRotateHead, data: b.Bytes()}
		}
	}

	readErr := make(chan error, 1)
	go func() {
		_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
		pr := protocol.NewReader(client)
		for i := range total {
			p, err := pr.ReadPacket()
			if err != nil {
				readErr <- fmt.Errorf("read %d: %w", i, err)
				return
			}
			if p.ID != pkts[i].id || !bytes.Equal(p.Data, pkts[i].data) {
				readErr <- fmt.Errorf("pkt %d mismatch: got (%#x, %x) want (%#x, %x)", i, p.ID, p.Data, pkts[i].id, pkts[i].data)
				return
			}
		}
		readErr <- nil
	}()

	// Copy pkts because writeBatch compacts its input slice in place.
	sendCopy := append([]sendPkt(nil), pkts...)
	if err := sess.writeBatch(sendCopy); err != nil {
		t.Fatal(err)
	}
	if err := <-readErr; err != nil {
		t.Fatal(err)
	}
	// With net.Pipe synchronous writes, at most 1 early packet may start before
	// the remaining 39 are coalesced into a single writeGroup WriteBatch call.
	if w := serverConn.writes.Load(); w > 2 {
		t.Fatalf("writeBatch produced %d socket writes for %d small packets, want <= 2", w, total)
	}
}

func TestWriteBatchSuppressionAnd775ProjectionErrors(t *testing.T) {
	s := simulationTestServer(t)
	q, _ := outboundPipe(t, s, false)
	q.ver = entityProfile(t, 775).version
	q.profile = entityProfile(t, 775)
	ids := q.ids()

	// Container suppression omits suppressed IDs while preserving other packets.
	q.suppressContainerUpdates.Store(true)
	err := q.writeBatch([]sendPkt{
		{id: ids.PlayMoveEntityPos, data: []byte{1, 0, 0, 0, 0, 0, 0, 1}},
		{id: ids.PlayContainerContent, data: []byte{9, 9}},
		{id: ids.PlayRotateHead, data: []byte{1, 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pkts := entityPackets(t, q)
	if len(pkts) != 2 || pkts[0].id != ids.PlayMoveEntityPos || pkts[1].id != ids.PlayRotateHead {
		t.Fatalf("unexpected packets after container suppression: %+v", pkts)
	}
	q.suppressContainerUpdates.Store(false)

	// Fatal 775 projection error flushes preceding valid packets before closing.
	err = q.writeBatch([]sendPkt{
		{id: ids.PlayRotateHead, data: []byte{7, 8}},
		{id: LatestVersion().IDs.PlayBlockEvent, data: []byte{0xFF}}, // truncated block event body fails 775 projection
		{id: ids.PlayRotateHead, data: []byte{9, 10}},
	})
	if err == nil || errors.Is(err, ErrJavaUnsupportedCosmetic) {
		t.Fatalf("expected fatal projection error, got %v", err)
	}
	if !q.gone() {
		t.Fatal("fatal projection error should close session queue")
	}
	pkts = entityPackets(t, q)
	if len(pkts) != 1 || pkts[0].id != ids.PlayRotateHead || !bytes.Equal(pkts[0].data, []byte{7, 8}) {
		t.Fatalf("expected only preceding valid packet before fatal projection error, got %+v", pkts)
	}
}

func TestPlayerTickFrameOrderingParity(t *testing.T) {
	t.Run("play_time_scoreboard_and_mixed_775_776", func(t *testing.T) {
		for _, workers := range []int{1, 4} {
			t.Run(fmt.Sprintf("workers%d", workers), func(t *testing.T) {
				s := simulationTestServer(t)
				s.SimulationWorkers = workers
				if out := s.runScoreboard("Op", []string{"objectives", "add", "pt", "minecraft.custom:minecraft.play_time"}); out.comp.translate != "commands.scoreboard.objectives.add.success" {
					t.Fatalf("add play_time objective: %+v", out)
				}
				if out := s.runScoreboard("Op", []string{"objectives", "setdisplay", "sidebar", "pt"}); out.comp.translate != "commands.scoreboard.objectives.display.set" {
					t.Fatalf("setdisplay play_time objective: %+v", out)
				}
				obs776, _ := fanoutPlayer(t, s, 776, "Obs776", 0.5, 0.5)
				obs775, _ := fanoutPlayer(t, s, 775, "Obs775", 1.5, 0.5)
				m1, e1 := fanoutPlayer(t, s, 776, "Mover1", 4.5, 0.5)
				m2, e2 := fanoutPlayer(t, s, 776, "Mover2", 6.5, 0.5)
				m3, e3 := fanoutPlayer(t, s, 775, "Mover3", 8.5, 0.5)
				movers := []*Entity{e1, e2, e3}
				for _, obs := range []*Session{obs776, obs775} {
					for _, e := range movers {
						obs.setTracked(e.ID, true)
					}
				}
				// Move all three movers, plus queue pose change on 776 m1 and 775 m3.
				for i, e := range movers {
					e.X += 0.25
					e.Yaw = float32(30 * (i + 1))
					e.HeadYaw = float32(45 * (i + 1))
				}
				m1.poseEmit.Store(5 + 1) // CROUCHING
				m3.poseEmit.Store(5 + 1) // CROUCHING
				// Drain any setup packets.
				entityPackets(t, obs776)
				entityPackets(t, obs775)
				_ = m2

				s.simulationAction(func() {
					s.playerTickForFrameOwned(0)
				})

				for _, obs := range []*Session{obs776, obs775} {
					ids := obs.ids()
					pkts := entityPackets(t, obs)
					var moveOrder []int32
					firstScoreIdx := -1
					scoreIdx := map[string]int{}
					lastMoveIdx := -1
					m1PoseIdx, m3PoseIdx := -1, -1
					for idx, p := range pkts {
						switch p.id {
						case ids.PlayMoveEntityPosRot:
							moveOrder = append(moveOrder, readVarIntID(t, p.data))
							lastMoveIdx = idx
						case ids.PlayRotateHead:
							lastMoveIdx = idx
						case ids.PlayUpdateScore:
							if firstScoreIdx < 0 {
								firstScoreIdx = idx
							}
							if holder, err := protocol.NewPacketReader(p.data).String(); err == nil {
								scoreIdx[holder] = idx
							}
						case ids.PlayEntityMetadata:
							eid := readVarIntID(t, p.data)
							if eid == e1.ID {
								m1PoseIdx = idx
							} else if eid == e3.ID {
								m3PoseIdx = idx
							}
						}
					}
					wantOrder := []int32{e1.ID, e2.ID, e3.ID}
					if len(moveOrder) != len(wantOrder) {
						t.Fatalf("%s: got moveOrder %v, want %v", obs.getName(), moveOrder, wantOrder)
					}
					for i := range wantOrder {
						if moveOrder[i] != wantOrder[i] {
							t.Fatalf("%s: moveOrder[%d] = %d, want %d (full %v)", obs.getName(), i, moveOrder[i], wantOrder[i], moveOrder)
						}
					}
					if firstScoreIdx < 0 || lastMoveIdx < 0 || lastMoveIdx >= firstScoreIdx {
						t.Fatalf("%s: expected all tracker moves (last=%d) before play_time scores (first=%d)", obs.getName(), lastMoveIdx, firstScoreIdx)
					}
					m1Score, ok1 := scoreIdx["Mover1"]
					m3Score, ok3 := scoreIdx["Mover3"]
					if !ok1 || !ok3 {
						t.Fatalf("%s: missing mover play_time scores: %v", obs.getName(), scoreIdx)
					}
					if m1PoseIdx < 0 || m1PoseIdx <= lastMoveIdx || m1PoseIdx >= m1Score {
						t.Fatalf("%s: 776 poseFlush idx=%d should land after moves (%d) and before Mover1 play_time (%d)", obs.getName(), m1PoseIdx, lastMoveIdx, m1Score)
					}
					if m3PoseIdx < 0 || m3PoseIdx <= m3Score {
						t.Fatalf("%s: 775 legacy poseFlush idx=%d should land after Mover3 play_time (%d)", obs.getName(), m3PoseIdx, m3Score)
					}
				}
			})
		}
	})

	t.Run("pending_bed_between_ordinary_movers", func(t *testing.T) {
		s := simulationTestServer(t)
		s.SimulationWorkers = 4
		obs, _ := fanoutPlayer(t, s, 776, "BedObs", 0.5, 0.5)
		_, e1 := fanoutPlayer(t, s, 776, "BedMover1", 2.5, 0.5)
		p2, e2 := fanoutPlayer(t, s, 776, "BedSleeper", 4.5, 0.5)
		_, e3 := fanoutPlayer(t, s, 776, "BedMover3", 6.5, 0.5)
		for _, e := range []*Entity{e1, e2, e3} {
			obs.setTracked(e.ID, true)
		}
		e1.X += 0.25
		e1.HeadYaw = 45
		p2.pendingBed = &bedUpdate{dim: p2.dimension(), head: world.Pos{X: 4, Y: -60, Z: 0}, foot: world.Pos{X: 4, Y: -60, Z: 1}, asleep: true}
		e2.X += 0.25
		e2.HeadYaw = 90
		e3.X += 0.25
		e3.HeadYaw = 135
		entityPackets(t, obs)

		s.simulationAction(func() {
			s.playerTickForFrameOwned(0)
		})

		ids := obs.ids()
		pkts := entityPackets(t, obs)
		type sig struct {
			id  int32
			eid int32
		}
		var got []sig
		for _, p := range pkts {
			if p.id == ids.PlayMoveEntityPos || p.id == ids.PlayEntityMetadata || p.id == ids.PlayRotateHead {
				got = append(got, sig{p.id, readVarIntID(t, p.data)})
			}
		}
		want := []sig{
			{ids.PlayMoveEntityPos, e1.ID},
			{ids.PlayRotateHead, e1.ID},
			{ids.PlayMoveEntityPos, e2.ID},
			{ids.PlayEntityMetadata, e2.ID},
			{ids.PlayRotateHead, e2.ID},
			{ids.PlayMoveEntityPos, e3.ID},
			{ids.PlayRotateHead, e3.ID},
		}
		if len(got) != len(want) {
			t.Fatalf("bed ordering got %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("bed ordering[%d] got %+v, want %+v (full %+v)", i, got[i], want[i], got)
			}
		}
	})

	t.Run("respawn_health_and_shared_flags_attributes", func(t *testing.T) {
		s := simulationTestServer(t)
		s.SimulationWorkers = 4
		obs, _ := fanoutPlayer(t, s, 776, "RespObs", 0.5, 0.5)
		p1, e1 := fanoutPlayer(t, s, 776, "RespMover", 2.5, 0.5)
		p2, e2 := fanoutPlayer(t, s, 776, "FlagsMover", 4.5, 0.5)
		obs.setTracked(e1.ID, true)
		obs.setTracked(e2.ID, true)

		// Player 1: respawnHealthDirty + dirty syncable attribute.
		p1.respawnHealthDirty = true
		p1.health = 20
		e1.X += 0.25
		e1.AttrDirty = true
		e1.AttrsDirty = map[string]bool{"max_health": true}

		// Player 2: sharedFlagsDirty + Creative reach attribute.
		p2.sharedFlagsDirty = true
		e2.X += 0.25
		e2.AttrDirty = true
		e2.AttrsDirty = map[string]bool{"block_interaction_range": true}
		entityPackets(t, obs)

		s.simulationAction(func() {
			s.playerTickForFrameOwned(0)
		})

		ids := obs.ids()
		pkts := entityPackets(t, obs)
		posOf := func(pktID, eid int32) int {
			for i, p := range pkts {
				if p.id == pktID && readVarIntID(t, p.data) == eid {
					return i
				}
			}
			return -1
		}
		m1 := posOf(ids.PlayMoveEntityPos, e1.ID)
		meta1 := posOf(ids.PlayEntityMetadata, e1.ID)
		attr1 := posOf(ids.PlayUpdateAttributes, e1.ID)
		if !(m1 >= 0 && meta1 > m1 && attr1 > meta1) {
			t.Fatalf("respawnHealthDirty order broken: move=%d meta=%d attr=%d", m1, meta1, attr1)
		}
		m2 := posOf(ids.PlayMoveEntityPos, e2.ID)
		meta2 := posOf(ids.PlayEntityMetadata, e2.ID)
		attr2 := posOf(ids.PlayUpdateAttributes, e2.ID)
		if !(m2 >= 0 && meta2 > m2 && attr2 > meta2) {
			t.Fatalf("sharedFlagsDirty+range order broken: move=%d meta=%d attr=%d", m2, meta2, attr2)
		}
	})

	t.Run("riding_head_and_dismount_pending", func(t *testing.T) {
		s := simulationTestServer(t)
		s.SimulationWorkers = 4
		obs, _ := fanoutPlayer(t, s, 776, "RideObs", 0.5, 0.5)
		rider, eRider := fanoutPlayer(t, s, 776, "Rider", 2.5, 0.5)
		_, eDismount := fanoutPlayer(t, s, 776, "Dismounted", 4.5, 0.5)
		_, eWalk := fanoutPlayer(t, s, 776, "Walker", 6.5, 0.5)
		for _, e := range []*Entity{eRider, eDismount, eWalk} {
			obs.setTracked(e.ID, true)
		}
		boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: 2.5, Y: -60, Z: 0.5})
		boat.Passengers = []int32{eRider.ID}
		rider.riding.Store(boat.ID)
		eRider.HeadYaw = 110

		eDismount.dismountPending = true
		eDismount.X += 0.25
		eWalk.X += 0.25
		eWalk.HeadYaw = 60
		entityPackets(t, obs)

		s.simulationAction(func() {
			s.playerTickForFrameOwned(0)
		})

		ids := obs.ids()
		pkts := entityPackets(t, obs)
		type sig struct {
			id  int32
			eid int32
		}
		var got []sig
		for _, p := range pkts {
			switch p.id {
			case ids.PlayRotateHead, ids.PlayEntityTeleportCB, ids.PlayMoveEntityPos:
				got = append(got, sig{p.id, readVarIntID(t, p.data)})
			}
		}
		want := []sig{
			{ids.PlayRotateHead, eRider.ID},
			{ids.PlayEntityTeleportCB, eDismount.ID},
			{ids.PlayMoveEntityPos, eWalk.ID},
			{ids.PlayRotateHead, eWalk.ID},
		}
		if len(got) != len(want) {
			t.Fatalf("riding/dismount order got %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("riding/dismount[%d] got %+v, want %+v", i, got[i], want[i])
			}
		}
	})
}

func BenchmarkBatchedTrackedPlayerFanout1000(b *testing.B) {
	const (
		n       = 1000
		gap     = 16
		view    = 4
		maxDist = float64(view * 16)
	)
	s := New("unused")
	b.Cleanup(s.Stop)
	s.dims[dimOverworld].skylight = false
	players := make([]*Session, n)
	width := int(math.Ceil(math.Sqrt(float64(n))))
	home := func(i int) (float64, float64) { return 8.5 + float64(i%width*gap), 8.5 + float64(i/width*gap) }
	for i := range players {
		q := &Session{
			server: s, id: int64(i + 1), ver: LatestVersion(),
			sendCh: make(chan sendPkt, 256), done: make(chan struct{}),
		}
		q.outPacketLimit = defaultOutboundPackets
		q.outByteLimit = defaultOutboundBytes
		q.state.Store(StatePlay)
		q.spawned.Store(true)
		q.dim.Store(s.dims[dimOverworld])
		q.entityID.Store(int32(i + 1))
		s.sessions.Store(q.id, q)
		players[i] = q
	}
	for i, qi := range players {
		xi, zi := home(i)
		for j, qj := range players {
			if i == j {
				continue
			}
			xj, zj := home(j)
			dx, dz := xi-xj, zi-zj
			if dx*dx+dz*dz <= maxDist*maxDist {
				qi.setTracked(qj.entityID.Load(), true)
			}
		}
	}
	updates := make([]pendingTrackedPlayerUpdate, n)
	for i, q := range players {
		id := q.entityID.Load()
		var mb, hb protocol.Buffer
		mb.VarInt(id)
		mb.Short(128)
		mb.Short(0)
		mb.Short(-128)
		mb.Byte(byte(i))
		mb.Byte(0)
		mb.Bool(true)
		hb.VarInt(id)
		hb.Byte(byte(i))
		updates[i] = pendingTrackedPlayerUpdate{
			body: id,
			dim:  dimOverworld,
			u: trackedPlayerUpdate{
				relative: mb.Bytes(),
				id:       func(ids idSet) int32 { return ids.PlayMoveEntityPosRot },
				head:     hb.Bytes(),
			},
		}
	}
	drain := func() {
		for _, q := range players {
			for len(q.sendCh) > 0 {
				q.retireOutbound(<-q.sendCh)
			}
		}
	}

	b.Run("serial_per_player", func(b *testing.B) {
		s.SimulationWorkers = 1
		b.ReportAllocs()
		for b.Loop() {
			for _, u := range updates {
				s.sendTrackedPlayerUpdate(u.body, u.dim, u.u)
			}
			b.StopTimer()
			drain()
			b.StartTimer()
		}
	})
	for _, workers := range []int{1, 4} {
		b.Run(fmt.Sprintf("batched_workers%d", workers), func(b *testing.B) {
			s.SimulationWorkers = workers
			b.ReportAllocs()
			for b.Loop() {
				for _, u := range updates {
					s.queueTrackedPlayerUpdate(u.body, u.dim, u.u)
				}
				s.flushTrackedPlayerBatch()
				b.StopTimer()
				drain()
				b.StartTimer()
			}
		})
	}
}
