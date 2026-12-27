package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

// The pilot sees the old coordinates with a new look for a collision.
// Excess speed rejects the look itself. Neither records player travel.
func TestBoatCorrectionKinds(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "Pilot", 1.5, 70, .5)
	sess.entityID.Store(911)
	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: 1.5, Y: 70, Z: .5, VehAnchor: [3]float64{1.5, 70, .5}, Passengers: []int32{911}})
	sess.riding.Store(boat.ID)
	sess.dimension().w.SetBlock(world.Pos{X: 4, Y: 70, Z: 0}, world.BlockStateMust("stone"))
	check := func(x float64, yaw, pitch float32) {
		t.Helper()
		s.handleMoveVehicle(sess, vehicleNumbersPacketForUnit([3]float64{x, 70, .5}, yaw, pitch))
		if sess.receivedMovementThisTick || boat.X != 1.5 || boat.Yaw != 45 || boat.Pitch != 90 || boat.Grounded || len(sess.sendCh) != 1 {
			t.Fatalf("x=%g: move=%t boat=%g look=(%g,%g) ground=%t packets=%d", x, sess.receivedMovementThisTick, boat.X, boat.Yaw, boat.Pitch, boat.Grounded, len(sess.sendCh))
		}
		pkt := materializeOutboundPacket(t, sess, <-sess.sendCh)
		want := vehicleNumbersPacketForUnit([3]float64{1.5, 70, .5}, 45, 90).Data
		if pkt.id != sess.ids().PlayMoveVehicleCB || string(pkt.data) != string(want[:32]) {
			t.Fatalf("got %x=%x", pkt.id, pkt.data)
		}
	}
	check(6.5, 405, -227)
	check(12.5, 61, 28)
}

func TestBoatFrameSpeedAnchor(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "FramePilot", 1.5, 70, .5)
	sess.entityID.Store(913)
	boat := s.entities.Spawn(&Entity{Type: mustEntityType("bamboo_raft"), Dim: dimOverworld, X: 1.5, Y: 70, Z: .5, VehAnchor: [3]float64{1.5, 70, .5}, Passengers: []int32{913}})
	sess.riding.Store(boat.ID)
	for i, x := range []float64{7.5, 11.5, 17.5, 1.5} {
		s.handleMoveVehicle(sess, vehicleNumbersPacketForUnit([3]float64{x, 70, .5}, float32(i+1)*15, 0))
		want := x
		if i == 2 {
			want = 11.5
		}
		if boat.X != want || boat.VehAnchor[0] != 1.5 {
			t.Fatalf("at %g boat %g anchor %v", x, boat.X, boat.VehAnchor)
		}
	}
	if len(sess.sendCh) != 1 || boat.Yaw != 60 {
		t.Fatalf("corrections %d final yaw %g", len(sess.sendCh), boat.Yaw)
	}
}

func TestWrappedDriverAngles(t *testing.T) {
	for _, tc := range []struct{ in, want float32 }{
		{180, -180}, {-540, -180}, {-360, float32(math.Copysign(0, -1))}, {1e25, -88}, {-1e30, -120}, {math.MaxFloat32, 0},
	} {
		if got := wrapDegrees32(tc.in); math.Float32bits(got) != math.Float32bits(tc.want) {
			t.Fatalf("wrap %g got %g want %g", tc.in, got, tc.want)
		}
	}
}
