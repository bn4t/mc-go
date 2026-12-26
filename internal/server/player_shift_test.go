package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestPlayerShiftTracker(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "ShiftTest", .5, 160, .5)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, X: .5, Y: 160, Z: .5})
	sess.setEntityID(e.ID)
	sess.spawned.Store(true)
	input := func(keys byte, flags uint32) {
		t.Helper()
		s.handlePlayerInput(sess, protocol.Packet{ID: IDPlayPlayerInputSB, Data: []byte{keys}})
		if got := sess.sharedFlags.Load(); got != flags || len(sess.sendCh) != 0 {
			t.Fatalf("input %x pairing flags %x want %x, queued %d", keys, got, flags, len(sess.sendCh))
		}
	}
	flush := func(entries ...byte) {
		t.Helper()
		s.poseFlush(sess)
		if len(entries) != 0 {
			if len(sess.sendCh) != 1 {
				t.Fatalf("queued %d packets for %x", len(sess.sendCh), entries)
			}
			p := materializeOutboundPacket(t, sess, <-sess.sendCh)
			var want protocol.Buffer
			want.VarInt(e.ID)
			want.Raw(entries)
			want.Byte(255)
			if p.id != IDPlayEntityMetadata || !bytes.Equal(p.data, want.Bytes()) {
				t.Fatalf("packet %x %x want metadata %x", p.id, p.data, want.Bytes())
			}
		}
		if len(sess.sendCh) != 0 {
			t.Fatalf("unexpected packets %d", len(sess.sendCh))
		}
		s.updatePlayerPose(sess)
	}
	sprint := func(action int32, flags uint32) {
		t.Helper()
		var b protocol.Buffer
		b.VarInt(e.ID)
		b.VarInt(action)
		b.VarInt(0)
		s.handlePlayerCommand(sess, protocol.Packet{ID: IDPlayPlayerCommandSB, Data: b.Bytes()})
		if got := sess.sharedFlags.Load(); got != flags || len(sess.sendCh) != 0 {
			t.Fatalf("sprint %d flags %x want %x, queued %d", action, got, flags, len(sess.sendCh))
		}
	}
	s.simulationAction(func() {
		sprint(1, 8)
		sprint(2, 0)
		flush(0, 0, 0)
		sprint(1, 8)
		flush(0, 0, 8)
		sprint(1, 8)
		flush()
		input(0x20, 10)
		input(0, 8)
		flush(0, 0, 8)
		flush()
		input(0x20, 10)
		flush(0, 0, 10)
		flush(6, 20, 5)
		input(0xff, 10)
		flush()
		input(0xdf, 8)
		flush(0, 0, 8)
		flush(6, 20, 0)
		input(0x20, 10)
		flush(0, 0, 10)
		input(0, 8)
		flush(0, 0, 8, 6, 20, 5)
		flush(6, 20, 0)
		flush()
	})
}

func TestInteractShiftAdmissionAndMount(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	rider := entityViewer(t, s, ProtocolVersion, "ShiftUse")
	cart := s.entities.Spawn(&Entity{Type: mustEntityType("minecart"), Dim: dimOverworld, X: 2.5, Y: -60, Z: .5})
	interact := func(id int32, secondary byte) {
		var b protocol.Buffer
		b.VarInt(id)
		b.VarInt(0)
		b.Byte(0)
		b.Byte(secondary)
		s.handleInteract(rider, protocol.Packet{ID: IDPlayInteractSB, Data: b.Bytes()})
	}
	s.simulationAction(func() {
		rider.beginTerrainLoad(s.TickCount())
		interact(cart.ID, 1)
		interact(cart.ID, 0)
		if rider.sharedFlagsDirty || rider.riding.Load() != 0 || len(cart.Passengers) != 0 {
			t.Fatal("early interaction changed Shift or occupied the cart")
		}
		rider.loaded.Store(true)
		interact(2147483000, 0xff)
		if !rider.sneaking || !rider.sharedFlagsDirty || rider.sharedFlags.Load() != 2 {
			t.Fatal("missing target did not set Shift")
		}
		s.poseFlush(rider)
		s.updatePlayerPose(rider)
		s.poseFlush(rider)
		e, ok := s.entities.GetPtr(rider.entityID.Load())
		if !ok || e.Pose != poseSneaking {
			t.Fatal("missing crouch after Shift")
		}
		s.handlePlayerInput(rider, protocol.Packet{ID: IDPlayPlayerInputSB, Data: []byte{0x20}})
		if rider.sharedFlagsDirty {
			t.Fatal("same key state dirtied flags twice")
		}
		interact(cart.ID, 0)
		if rider.riding.Load() != cart.ID || e.Riding != cart.ID || rider.sneaking || !rider.sharedFlagsDirty || rider.sharedFlags.Load() != 0 {
			t.Fatal("primary action did not release Shift and mount")
		}
		if e.Pose != poseStanding || rider.poseEmit.Load() != poseStanding+1 {
			t.Fatal("mount did not queue standing pose with Shift release")
		}
	})
}

func TestRespawnClearsPendingShiftAndPose(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "FreshInput", .5, 160, .5)
	body := s.entities.Spawn(&Entity{Type: mustEntityType("player"), Dim: dimOverworld, X: .5, Y: 160, Z: .5})
	sess.setEntityID(body.ID)
	s.simulationAction(func() {
		sess.sprinting = true
		sess.setShiftKey(true)
		s.updatePlayerPose(sess)
		if body.Pose != poseSneaking || sess.poseEmit.Load() == 0 || !sess.sharedFlagsDirty || sess.sharedFlags.Load() != 0x0a {
			t.Fatal("missing pending sprint and crouch")
		}
		sess.dead = true
		s.respawnPlayer(sess)
		if sess.sneaking || sess.sprinting || sess.sharedFlagsDirty || sess.sharedFlags.Load() != 0 {
			t.Fatal("old input flags survived respawn")
		}
		if body.Pose != poseStanding || sess.poseEmit.Load() != 0 {
			t.Fatal("old pose or pending update survived respawn")
		}
		if !sess.respawnHealthDirty {
			t.Fatal("missing first health update")
		}
		s.poseFlush(sess)
		if sess.respawnHealthDirty {
			t.Fatal("first health update remained pending")
		}
	})
}
