package server

import (
	"context"
	"net"
	"testing"

	"mc-go/internal/event"
	"mc-go/internal/plugin"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// enforceSession tracks a fake play-stage session without a network
// flow: writes land in the buffered queue for direct inspection.
func enforceSession(t *testing.T, s *Server, name string) (*Session, net.Conn) {
	t.Helper()
	cc, sc := net.Pipe()
	sess := &Session{
		id:     s.nextID.Add(1),
		server: s,
		conn:   sc,
		sendCh: make(chan sendPkt, 64),
		done:   make(chan struct{}),
		ver:    LatestVersion(),
	}
	sess.teleportNext.Store(1)
	sess.setIdentity(name, offlineUUID(name))
	sess.state.Store(StatePlay)
	sess.setMode(byte(s.GameMode))
	sess.setPos(8.5, 65, 8.5, 90, 0, true)
	sess.playerRecord.java, sess.playerRecord.core = sess, s
	s.simulationAction(func() {
		if err := s.reservePlayerOwned(context.Background(), &sess.playerRecord); err != nil {
			t.Fatal(err)
		}
		s.replacePlayersOwned(&sess.playerRecord)
		s.commitPlayerAdmissionOwned(&sess.playerRecord)
	})
	s.track(sess)
	t.Cleanup(func() {
		_ = cc.Close()
		_ = sc.Close()
		s.simulationAction(func() { s.untrack(sess) })
	})
	return sess, cc
}

func TestPlayerStateOf(t *testing.T) {
	s := New("unused")
	sess, _ := enforceSession(t, s, "Warden")
	sess.rtt.Store(int64(25_000_000))

	st, ok := s.PlayerStateOf("Warden")
	if !ok {
		t.Fatal("no state for tracked player")
	}
	if st.X != 8.5 || st.Y != 65 || st.Z != 8.5 || st.Yaw != 90 || !st.OnGround {
		t.Fatalf("state = %+v", st)
	}
	if st.Latency != 25_000_000 {
		t.Fatalf("latency = %v", st.Latency)
	}
	if st.Gamemode != 1 {
		t.Fatalf("gamemode = %d", st.Gamemode)
	}
	s.simulationAction(func() { sess.setMode(0) })
	if survival, _ := s.PlayerStateOf("Warden"); survival.Gamemode != 0 {
		t.Fatalf("survival gamemode = %d", survival.Gamemode)
	}
	if _, ok := s.PlayerStateOf("Nobody"); ok {
		t.Fatal("state for unknown player")
	}
	var _ plugin.PlayerState = st
}

func TestTeleportPlayer(t *testing.T) {
	s := New("unused")
	enforceSession(t, s, "Warden")
	ch, unsub := s.Bus().Subscribe(event.TopicPlayerTeleport, 8)
	defer unsub()

	if !s.TeleportPlayer("Warden", 100.5, 70, -40.5) {
		t.Fatal("teleport failed")
	}
	st, _ := s.PlayerStateOf("Warden")
	if st.X != 100.5 || st.Y != 70 || st.Z != -40.5 {
		t.Fatalf("state after teleport = %+v", st)
	}
	select {
	case e := <-ch:
		tp := e.Data.(PlayerTeleport)
		if tp.Name != "Warden" || tp.X != 100.5 {
			t.Fatalf("teleport event = %+v", tp)
		}
	default:
		t.Fatal("no teleport event")
	}
	if s.TeleportPlayer("Nobody", 0, 65, 0) {
		t.Fatal("teleport of unknown player succeeded")
	}
}

func TestTeleportFlushesSeenDestinationChanges(t *testing.T) {
	s := simulationTestServer(t)
	sess, _ := enforceSession(t, s, "Warden")
	d := sess.dimension()
	sess.spawned.Store(true)
	sess.queued = map[[2]int]bool{{0, 0}: true, {1, 0}: true}
	sess.sent = map[[2]int]bool{{0, 0}: true, {1, 0}: true}
	sess.liveTarget = joinPreparationTarget{dimension: d, radius: 1, incarnation: sess.ID()}
	sess.liveTargetSet = true
	s.ticking.Store(true)
	defer s.ticking.Store(false)
	s.simulationAction(func() {
		feet := world.Pos{X: 2, Y: 70, Z: 2}
		nearby := world.Pos{X: 3, Y: 70, Z: 2}
		outer := world.Pos{X: 17, Y: 70, Z: 2}
		d.w.SetBlock(feet, world.Air)
		d.w.SetBlock(nearby, world.Stone)
		d.w.SetBlock(outer, world.Dirt)
		s.broadcastBlockState(d, feet, world.Air)
		s.broadcastBlockState(d, nearby, world.Stone)
		s.broadcastBlockState(d, outer, world.Dirt)
		sec := (feet.Y - d.minY) >> 4
		d.lightDirty = map[[2]int]map[int]bool{{0, 0}: {sec: true}, {1, 0}: {sec: true}}

		if !s.teleportPlayerOwned("Warden", 2.5, 70, 2.5) {
			t.Fatal("teleport failed")
		}
		ids := sess.ids()
		packets := entityPackets(t, sess)
		if len(packets) < 3 || packets[0].id != ids.PlaySyncPos ||
			packets[1].id != ids.PlayUpdateLight || packets[2].id != ids.PlaySectionBlocksUpdate {
			t.Fatalf("arrival packets = %+v", packets)
		}
		r := protocol.NewPacketReader(packets[2].data)
		_, _ = r.Long()
		count, err := r.VarInt()
		if err != nil || count != 2 {
			t.Fatalf("destination section count = %d, %v", count, err)
		}
		for _, change := range []struct {
			pos   world.Pos
			state world.Block
		}{{nearby, world.Stone}, {feet, world.Air}} {
			_, local := blockChangeSlot(d, change.pos)
			value, err := r.VarLong()
			if want := int64(change.state)<<12 | int64(local); err != nil || value != want {
				t.Fatalf("section change %v = %d, %v, want %d", change.pos, value, err, want)
			}
		}

		s.lightChangesFlushStep()
		s.blockChangesFlushStep()
		packets = entityPackets(t, sess)
		if len(packets) != 2 || packets[0].id != ids.PlayUpdateLight || packets[1].id != ids.PlayBlockUpdateCB {
			t.Fatalf("ordinary flush packets = %+v", packets)
		}
		r = protocol.NewPacketReader(packets[1].data)
		x, y, z, err := r.Position()
		if err != nil || (world.Pos{X: int(x), Y: int(y), Z: int(z)}) != outer {
			t.Fatalf("ordinary flush position = (%d,%d,%d), %v", x, y, z, err)
		}
	})
}

func TestKickPlayer(t *testing.T) {
	s := New("unused")
	sess, _ := enforceSession(t, s, "Warden")

	if !s.KickPlayer("Warden", "test kick") {
		t.Fatal("kick failed")
	}
	select {
	case pkt := <-sess.sendCh:
		pkt = materializeOutboundPacket(t, sess, pkt)
		if pkt.id != IDPlayDisconnect {
			t.Fatalf("kick packet = %#x", pkt.id)
		}
		// Reason is an NBT TAG_String root, not a VarInt-prefixed JSON
		// string — the client fails to decode the latter.
		if want := "\x08\x00\x09test kick"; string(pkt.data) != want {
			t.Fatalf("kick payload = %q, want %q", pkt.data, want)
		}
	default:
		t.Fatal("no kick packet queued")
	}
	if s.KickPlayer("Nobody", "x") {
		t.Fatal("kick of unknown player succeeded")
	}
}
