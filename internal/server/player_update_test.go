package server

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/internal/protocol"
)

func TestTrackedPlayerUpdateRecipients(t *testing.T) {
	s := simulationTestServer(t)
	owner := entityViewer(t, s, 776, "Turn")
	id := owner.entityID.Load()
	e := &Entity{ID: id, Type: EntityTypePlayer, Dim: dimOverworld, X: .5, Y: -60, Z: .5, Grounded: true, javaPlayer: owner, SyncCount: 1}
	s.latchSyncBaseline(e)
	var players []*Session
	for i := range 220 {
		q := entityViewer(t, s, int32(775+i%2), fmt.Sprintf("Turn%03d", i))
		q.setTracked(id, true)
		players = append(players, q)
		switch i {
		case 0:
			q.state.Store(StateLogin)
		case 1:
			q.dim.Store(s.dims[dimNether])
		case 2:
			q.spawned.Store(false)
		case 3:
			q.setTracked(id, false)
		case 4:
			q.outPacketLimit = 1
		}
	}
	for step, workers := range []int{1, 2, 4, 0} {
		s.SimulationWorkers = workers
		e.X += .25
		e.Yaw += 30
		e.HeadYaw += 45
		s.mobMoveSync(e)
		var delta, head protocol.Buffer
		delta.VarInt(id)
		delta.Short(1024)
		delta.Short(0)
		delta.Short(0)
		delta.Byte(angleByte(e.Yaw))
		delta.Byte(0)
		delta.Bool(true)
		head.VarInt(id)
		head.Byte(angleByte(e.HeadYaw))
		for i, q := range players {
			packets := entityPackets(t, q)
			if i < 4 || i == 4 && step != 0 {
				if len(packets) != 0 {
					t.Fatalf("step=%d ineligible player %d received %d packets", step, i, len(packets))
				}
				continue
			}
			if len(packets) < 1 || packets[0].id != q.ids().PlayMoveEntityPosRot || !bytes.Equal(packets[0].data, delta.Bytes()) {
				t.Fatalf("step=%d viewer=%d bad move", step, i)
			}
			if i == 4 {
				if len(packets) != 1 || !q.gone() {
					t.Fatal("second packet should close saturated peer")
				}
				continue
			}
			if len(packets) != 2 || packets[1].id != q.ids().PlayRotateHead || !bytes.Equal(packets[1].data, head.Bytes()) || q.gone() {
				t.Fatalf("step=%d viewer=%d bad head", step, i)
			}
			if q.outPackets != 0 || q.outBytes != 0 {
				t.Fatal("outbound charge retained")
			}
		}
		for _, p := range s.simulation.trackViewers[:cap(s.simulation.trackViewers)] {
			if p != nil {
				t.Fatal("viewer retained after update")
			}
		}
		if len(owner.sendCh) != 0 {
			t.Fatal("self echo")
		}
	}
}

func TestTrackedPlayerUpdateOrder(t *testing.T) {
	s := simulationTestServer(t)
	owner := entityViewer(t, s, 776, "OwnerTurn")
	id := owner.entityID.Load()
	q := entityViewer(t, s, 776, "ViewerTurn")
	q.setTracked(id, true)
	e := &Entity{ID: id, Type: EntityTypePlayer, Dim: dimOverworld, X: .5, Y: -60, Z: .5, Grounded: true, javaPlayer: owner, SyncCount: 1}
	s.latchSyncBaseline(e)
	check := func(ids ...int32) {
		t.Helper()
		s.mobMoveSync(e)
		packets := entityPackets(t, q)
		if len(packets) != len(ids) {
			t.Fatalf("got %d packets, want %v", len(packets), ids)
		}
		for i, p := range packets {
			if p.id != ids[i] {
				t.Fatalf("packet %d got %x want %x", i, p.id, ids[i])
			}
		}
	}
	ids := q.ids()
	e.HeadYaw = 80
	check(ids.PlayRotateHead)
	e.Z += .25
	check(ids.PlayMoveEntityPos)
	e.Pitch = 65
	check(ids.PlayMoveEntityRot)
	e.Z += .25
	e.HeadYaw = 135
	check(ids.PlayMoveEntityPos, ids.PlayRotateHead)
	e.Yaw = 75
	e.HeadYaw = 180
	check(ids.PlayMoveEntityRot, ids.PlayRotateHead)
	check()
	owner.pendingBed = &bedUpdate{dim: owner.dimension(), asleep: true}
	e.Z += .25
	e.HeadYaw = 215
	check(ids.PlayMoveEntityPos, ids.PlayEntityMetadata, ids.PlayRotateHead)
	if owner.pendingBed != nil {
		t.Fatal("pending bed was not published")
	}
	check()
}

func BenchmarkTrackedPlayerUpdate(b *testing.B) {
	for _, n := range []int{12, 96, 1000} {
		s := New("unused")
		b.Cleanup(s.Stop)
		players := make([]*Session, n)
		const id int32 = 431
		for i := range players {
			q := &Session{server: s, id: int64(i + 1), ver: LatestVersion(), sendCh: make(chan sendPkt, 4), done: make(chan struct{})}
			q.state.Store(StatePlay)
			q.spawned.Store(true)
			s.sessions.Store(q.id, q)
			q.setTracked(id, true)
			players[i] = q
		}
		e := &Entity{ID: id, Type: EntityTypePlayer, Dim: dimOverworld}
		u := trackedPlayerUpdate{id: func(ids idSet) int32 { return ids.PlayMoveEntityPosRot }, relative: []byte{0xaf, 3, 4, 0, 0, 0, 0, 0, 3, 0, 1}, head: []byte{0xaf, 3, 3}}
		for _, workers := range []int{-1, 1, 4} {
			b.Run(fmt.Sprintf("viewers%d/workers%d", n, workers), func(b *testing.B) {
				s.SimulationWorkers = workers
				b.ReportAllocs()
				for b.Loop() {
					if workers < 0 {
						s.broadcastToTrackers(e, u.relative, u.id)
						s.broadcastToTrackers(e, u.head, func(ids idSet) int32 { return ids.PlayRotateHead })
					} else {
						s.sendTrackedPlayerUpdate(id, dimOverworld, u)
					}
					for _, q := range players {
						q.retireOutbound(<-q.sendCh)
						q.retireOutbound(<-q.sendCh)
					}
				}
			})
		}
	}
}
