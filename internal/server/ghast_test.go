package server

import (
	"fmt"
	"math"
	"testing"

	"mc-go/internal/protocol"
)

func TestGhastShotFrame(t *testing.T) {
	for _, tc := range []struct {
		name    string
		x, y, z float64
		want    string
	}{
		{"axial", .5, -60, 14.5, "3fe0000000000004c04cc000000000004025000000000000f9ff735afbf1008000"},
		{"diagonal", 5.5, -57, 13.5, "40104188d0000000c04b400000000000402388866800000049ef7528f539007100"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New("unused")
			t.Cleanup(s.Stop)
			shooter := s.entities.Spawn(&Entity{
				Dim: "empty", Type: mustEntityType("ghast"), Living: true, Silent: true,
				X: tc.x, Y: tc.y, Z: tc.z, Yaw: float32(-math.Atan2(.5-tc.x, .5-tc.z) * 180 / math.Pi),
			})
			st := flyerOf(shooter)
			st.chargeTime = 19
			s.ghastShootTick(shooter, st, .5, -60, .5)
			if st.chargeTime != -40 || s.entities.Count() != 2 {
				t.Fatalf("cooldown %d, entities %d", st.chargeTime, s.entities.Count())
			}
			for _, fb := range s.entities.All() {
				if fb.ID == shooter.ID {
					continue
				}
				if fb.Type != mustEntityType("fireball") || fb.arrowShooter != shooter.ID {
					t.Fatalf("type %d shooter %d", fb.Type, fb.arrowShooter)
				}
				r := protocol.NewPacketReader(encodeSpawn(&fb))
				r.VarInt()
				r.UUID()
				r.VarInt()
				body, err := r.Read(33)
				id, end := r.VarInt()
				if err != nil || end != nil || r.Remaining() != 0 || id != shooter.ID || fmt.Sprintf("%x", body) != tc.want {
					t.Fatalf("fireball %x owner %d, want %s owner %d", body, id, tc.want, shooter.ID)
				}
			}
		})
	}
}

func TestGhastChargeFrame(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("ghast"), Living: true, TickCount: 2, SyncCount: 5, X: .5, Y: 160, Z: .5})
	st := flyerOf(e)
	for _, on := range []bool{true, false} {
		st.setGhastCharging(on)
		var pair, early protocol.Buffer
		flyerMetaPack(&pair, e, "ghast")
		flyerMetaDirty(&early, e, "ghast")
		if len(early.Bytes()) != 0 || st.chargingSent == on || !st.chargingPending {
			t.Fatal("charge transition escaped on the AI pass")
		}
		if got := fmt.Sprintf("%x", pair.Bytes()); on && got != "100801" || !on && got != "" {
			t.Fatalf("pairing data %s for charging %t", got, on)
		}
		s.mobSyncLivingFrame(e)
		if st.chargingPending || !e.MetaDirty || st.chargingSent == on {
			t.Fatal("charge not scheduled for the following tracker pass")
		}
		var next, repeat protocol.Buffer
		flyerMetaDirty(&next, e, "ghast")
		st.setGhastCharging(on)
		flyerMetaDirty(&repeat, e, "ghast")
		want := "100800"
		if on {
			want = "100801"
		}
		if got := fmt.Sprintf("%x", next.Bytes()); got != want || st.chargingSent != on || st.chargingPending || len(repeat.Bytes()) != 0 {
			t.Fatalf("charge %t next %s repeat %x", on, got, repeat.Bytes())
		}
	}
}
