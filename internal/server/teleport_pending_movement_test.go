package server

import (
	"bytes"
	"testing"

	"mc-go/internal/event"
	"mc-go/internal/protocol"
)

func TestPendingTeleportRetryAndLook(t *testing.T) {
	s := New("unused")
	sess, _ := enforceSession(t, s, "LateView")
	sess.loaded.Store(true)
	sess.setPos(12.5, 70, 8.5, -22, 15, false)
	ent := s.entities.Spawn(&Entity{Type: EntityTypePlayer, javaPlayer: sess, Dim: dimOverworld, X: 12.5, Y: 70, Z: 8.5, Yaw: -22, Pitch: 15, HeadYaw: -22, MotionY: -.375})
	sess.setEntityID(ent.ID)
	sess.fallDistance = 2.75
	// The player record already holds the resolved command position.
	// A retry must send absolute coordinates even when the first packet
	// used relative x and z and the client turned in the meantime.
	sess.locTicks = 45
	if err := s.sendSyncPosFlags(sess, 4, 70, 0, -22, 15, 5); err != nil {
		t.Fatal(err)
	}
	first := readPumpQueue(t, sess)
	if len(first) != 1 || first[0].ID != IDPlaySyncPos || !teleportPending(sess) {
		t.Fatalf("initial sync %#v", first)
	}
	moves, done := s.Bus().Subscribe(event.TopicPlayerMove, 8)
	defer done()
	stale := [3]float64{8.5, 50, 8.5}
	sess.locTicks += 20
	s.handleMove(sess, playerNumbersPacketForUnit(sess, 0, stale, 431, -150))
	if frames := readPumpQueue(t, sess); len(frames) != 0 {
		t.Fatalf("premature retry %v", frames)
	}
	check := func(yaw, pitch float32) {
		t.Helper()
		x, y, z, a, b, ground := sess.Pos()
		if x != 12.5 || y != 70 || z != 8.5 || ground || a != yaw || b != pitch || sess.fallDistance != 2.75 {
			t.Fatalf("waiting pose %v %v %v, look %v %v, ground %t, fall %v", x, y, z, a, b, ground, sess.fallDistance)
		}
		if ent.X != x || ent.Y != y || ent.Z != z || ent.Yaw != yaw || ent.HeadYaw != yaw || ent.Pitch != pitch || ent.MotionY != -.375 {
			t.Fatalf("tracker %g %g %g, look %g %g head %g motion %g", ent.X, ent.Y, ent.Z, ent.Yaw, ent.Pitch, ent.HeadYaw, ent.MotionY)
		}
		select {
		case <-moves:
			t.Fatal("published a stale move")
		default:
		}
	}
	check(71, -90)
	sess.locTicks++
	s.handleMove(sess, playerNumbersPacketForUnit(sess, 0, stale, 45, 3))
	check(45, 3)
	var expected protocol.Buffer
	expected.VarInt(2)
	for _, v := range []float64{12.5, 70, 8.5, 0, 0, 0} {
		expected.Double(v)
	}
	expected.Float(71)
	expected.Float(-90)
	expected.Int(0)
	frames := readPumpQueue(t, sess)
	if len(frames) != 1 || frames[0].ID != IDPlaySyncPos || !bytes.Equal(frames[0].Data, expected.Bytes()) {
		t.Fatalf("retry %v, want %x", frames, expected.Bytes())
	}
	ack := func(id int32) {
		s.routeTeleportConfirm(sess, protocol.Packet{ID: IDPlayTeleportConfirmSB, Data: protocol.AppendVarInt(nil, id)})
	}
	ack(1)
	sess.locTicks += 20
	s.handleMove(sess, playerNumbersPacketForUnit(sess, 1, stale, 0, 0))
	check(45, 3)
	if !teleportPending(sess) || len(readPumpQueue(t, sess)) != 0 {
		t.Fatal("old confirmation released or retried the new teleport")
	}
	ack(2)
	if teleportPending(sess) {
		t.Fatal("newest confirmation did not release movement")
	}
}
