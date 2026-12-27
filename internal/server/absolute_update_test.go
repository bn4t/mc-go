package server

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	"mc-go/internal/protocol"
)

func TestAbsoluteUpdateRecipients(t *testing.T) {
	s := simulationTestServer(t)
	s.simulation.workers.start()
	defer s.simulation.workers.stop()
	owner := entityViewer(t, s, 776, "Jump")
	id := owner.entityID.Load()
	owner.setTracked(id, true)
	var viewers []*Session
	for i := range 273 {
		q := entityViewer(t, s, int32(775+i%2), fmt.Sprintf("Look%03d", i))
		viewers = append(viewers, q)
		q.setTracked(id, true)
		switch i {
		case 0:
			q.state.Store(StateLogin)
		case 1:
			q.spawned.Store(false)
		case 2:
			q.dim.Store(s.dims[dimNether])
		case 3:
			q.setTracked(id, false)
		case 4:
			s.sessions.Delete(q.id)
		case 5:
			q.outPacketLimit = 1
		case 6:
			s.sessions.Delete(q.id)
			q.setTracked(id, true)
			s.sessions.Store(q.id, q)
		case 7:
			q.outByteLimit = 1
		}
	}
	var impulse protocol.Buffer
	impulse.VarInt(id)
	impulse.Raw([]byte{0xf9, 0xff, 0x7f, 0xff, 0xff, 0xf9}) // vertical unit impulse
	for step, workers := range []int{1, 4, 2, 0} {
		s.SimulationWorkers = workers
		y := float64(step) - 59.5
		velocity := [3]float64{0, 1, 0}
		if step == 2 {
			velocity = [3]float64{}
		}
		kick := step != 1
		s.broadcastEntityPositionSync(owner, id, 1.25, y, -3.5, 80, 5, false, velocity, kick)
		if len(owner.sendCh) != 0 {
			t.Fatal("sender received its own update")
		}
		for i, q := range viewers {
			packets := entityPackets(t, q)
			if i < 5 || i == 7 || i == 5 && step > 0 {
				if len(packets) != 0 || i == 7 && !q.gone() {
					t.Fatalf("step %d ineligible or saturated viewer %d", step, i)
				}
				continue
			}
			v := [3]float64{}
			if q.ver.Protocol == 776 {
				v = velocity
				if kick && v[1] != 0 {
					if len(packets) == 0 || packets[0].id != q.ids().PlaySetEntityMotion || !bytes.Equal(packets[0].data, impulse.Bytes()) {
						t.Fatalf("step %d viewer %d wrong impulse", step, i)
					}
					packets = packets[1:]
				}
			}
			if i == 5 {
				if len(packets) != 0 || !q.gone() {
					t.Fatal("missing overflow after impulse")
				}
				continue
			}
			var b protocol.Buffer
			b.VarInt(id)
			for _, x := range []float64{1.25, y, -3.5, v[0], v[1], v[2]} {
				b.Double(x)
			}
			b.Float(80)
			b.Float(5)
			b.Bool(false)
			if len(packets) != 1 || packets[0].id != q.ids().PlayEntityTeleportCB || !bytes.Equal(packets[0].data, b.Bytes()) || q.gone() {
				t.Fatalf("step %d viewer %d absolute update mismatch", step, i)
			}
			if q.outPackets != 0 || q.outBytes != 0 {
				t.Fatal("queue charge retained")
			}
		}
	}
}

func TestAbsoluteUpdateVisibility(t *testing.T) {
	s := simulationTestServer(t)
	q := entityViewer(t, s, 776, "Here")
	away := entityViewer(t, s, 776, "Away")
	away.dim.Store(s.dims[dimNether])
	e := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Dim: dimOverworld, Living: true, X: 801.5, Y: -60, Z: .5})
	for _, player := range []*Session{q, away} {
		player.setTracked(e.ID, true)
	}
	check := func(id int32, except, recipient *Session) {
		t.Helper()
		s.broadcastEntityTeleport(except, id, 801.5, -60, .5, 0, 0, true)
		for _, p := range []*Session{q, away} {
			packets := entityPackets(t, p)
			if p != recipient {
				if len(packets) != 0 {
					t.Fatal("unexpected recipient", p.id)
				}
			} else if len(packets) != 1 || packets[0].id != p.ids().PlayEntityTeleportCB || !bytes.Equal(packets[0].data, encodeEntityTeleport(id, 801.5, -60, .5, 0, 0, true)) {
				t.Fatal("expected position", p.id)
			}
		}
	}
	e.lastSect = sectOf(e.X, e.Y, e.Z)
	check(e.ID, nil, q)
	e.Dormant = true
	check(e.ID, nil, nil)
	e.Dormant = false
	e.lastSect = sectOf(.5, -60, .5)
	check(e.ID, nil, nil)
	const missing int32 = 9990123
	q.setTracked(missing, true)
	away.setTracked(missing, true)
	check(missing, nil, q)
	sender := entityViewer(t, s, 776, "Sender")
	sender.dim.Store(s.dims[dimNether])
	check(missing, sender, away)
	away.clearTracked()
	check(missing, sender, nil)
}

func TestAbsoluteUpdateChurn(t *testing.T) {
	s := simulationTestServer(t)
	q := entityViewer(t, s, 776, "Switch")
	fixed := entityViewer(t, s, 776, "Fixed")
	subject := entityViewer(t, s, 776, "Subject")
	id := subject.entityID.Load()
	fixed.setTracked(id, true)
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 120 {
			q.setTracked(id, true)
			s.sessions.Delete(q.id)
			s.sessions.Store(q.id, q)
			q.clearTracked()
		}
	})
	for i := range 120 {
		s.broadcastEntityTeleport(nil, id, float64(i), 4, 4, 0, 0, true)
	}
	wg.Wait()
	packets := entityPackets(t, fixed)
	if len(packets) != 120 {
		t.Fatal("stable receiver lost updates")
	}
	for i, p := range packets {
		if !bytes.Equal(p.data, encodeEntityTeleport(id, float64(i), 4, 4, 0, 0, true)) {
			t.Fatal("out of order", i)
		}
	}
	if len(q.sendCh) > 120 || q.tracksEntity(id) {
		t.Fatal("pair churn duplicated or retained")
	}
	if got := s.sessions.viewersOf(id, nil); len(got) != 1 || got[0] != fixed {
		t.Fatal("stale index")
	}
}

// Hold the directory population fixed. Include retirement so every
// measured update must deliver both packets to each current viewer.
func BenchmarkAbsolutePlayerUpdate(b *testing.B) {
	for _, count := range []int{0, 12, 1000} {
		b.Run(fmt.Sprintf("viewers%d", count), func(b *testing.B) {
			s := New("unused")
			b.Cleanup(s.Stop)
			s.simulation.workers.start()
			defer s.simulation.workers.stop()
			e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, Dim: dimOverworld})
			viewers := make([]*Session, 0, count)
			for i := range 1000 {
				q := &Session{id: int64(i + 1), server: s, ver: LatestVersion(), sendCh: make(chan sendPkt, 4), done: make(chan struct{})}
				q.state.Store(StatePlay)
				q.spawned.Store(true)
				s.sessions.Store(q.id, q)
				if i < count {
					q.setTracked(e.ID, true)
					viewers = append(viewers, q)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				s.broadcastEntityPositionSync(nil, e.ID, 5, 64, 7, 20, 5, false, [3]float64{0, 1, 0}, true)
				for _, q := range viewers {
					if len(q.sendCh) != 2 {
						b.Fatal("missing takeoff")
					}
					q.retireOutbound(<-q.sendCh)
					q.retireOutbound(<-q.sendCh)
				}
			}
		})
	}
}
func TestAbsoluteUpdateViewerReuse(t *testing.T) {
	s := simulationTestServer(t)
	d := &s.sessions
	f := entityViewer(t, s, 776, "First")
	g := entityViewer(t, s, 776, "Second")
	f.setTracked(101, true)
	g.setTracked(102, true)
	outer := d.takePairedViewers(101)
	if len(outer.list) != 1 || outer.list[0] != f {
		t.Fatal("outer selection")
	}
	inner := d.takePairedViewers(102)
	if len(inner.list) != 1 || inner.list[0] != g || inner == outer || outer.list[0] != f {
		t.Fatal("inner selection reused a live buffer")
	}
	d.releasePairedViewers(inner)
	d.releasePairedViewers(outer)
	spare := d.unusedViewers.Load()
	if spare == nil || len(spare.list) != 0 || cap(spare.list) == 0 {
		t.Fatal("no empty reserve")
	}
	check := func() {
		for _, q := range spare.list[:cap(spare.list)] {
			if q != nil {
				t.Fatal("retired recipient retained")
			}
		}
	}
	check()
	s.broadcastEntityTeleport(nil, 101, 1, 2, 3, 4, 5, true)
	if d.unusedViewers.Load() != spare || len(entityPackets(t, f)) != 1 || len(entityPackets(t, g)) != 0 {
		t.Fatal("wrong reused audience")
	}
	check()
}
