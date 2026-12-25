package server

import (
	"bytes"
	"testing"

	"mc-go/internal/world"
)

func TestJumpSeatAndCooldown(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.setGameTimeBase(300)
	saddle := ItemStack{ID: world.ItemIDs["saddle"], Count: 1}
	e := s.entities.Spawn(&Entity{Type: mustEntityType("camel"), Dim: dimOverworld, Living: true, NoGravity: true, NoAI: true, Silent: true, X: .5, Y: 162, Z: .5, LastPoseTick: 1, SaddleItem: saddle})
	frozenScalePlayer(t, s, "Lead", e)
	frozenScalePlayer(t, s, "Tail", e)
	driver := s.findPlayerByNameOwned("Lead").java
	second := s.findPlayerByNameOwned("Tail").java
	s.SetFrozen(true)
	s.vehicleStartJump(second, 50)
	if e.Dashing || e.DashCooldown != 0 {
		t.Fatal("second rider controlled camel")
	}
	s.vehicleStartJump(driver, 80)
	if !e.Dashing || e.DashCooldown != 55 {
		t.Fatalf("start = %v/%d", e.Dashing, e.DashCooldown)
	}
	// Both passengers share one mount clock. Repeating a start does not
	// extend the cooldown and an airborne camel can still have its flag.
	for i := 1; i <= 55; i++ {
		s.frozenMountedScaleCallbacksOwned()
		if i == 6 {
			s.vehicleStartJump(driver, 90)
		}
		if !e.Dashing || e.DashCooldown != 55-int32(i) {
			t.Fatalf("frame %d: %v/%d", i, e.Dashing, e.DashCooldown)
		}
	}
	e.Grounded = true
	s.frozenMountedScaleCallbacksOwned()
	if e.Dashing || e.DashCooldown != 54 {
		t.Fatalf("late landing = %v/%d", e.Dashing, e.DashCooldown)
	}
}

func TestNautilusDashTracking(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, kind := range []string{"nautilus", "zombie_nautilus"} {
		e := &Entity{Type: mustEntityType(kind), Dim: dimOverworld, Living: true, Silent: true, AirSupply: mobMaxAirSupply(kind)}
		encodeLivingMetadataDirty(e, nil)
		e.setMountDash(true, 40)
		active := []byte{20, 8, 1, 255}
		if body := encodeLivingMetadata(e, nil); !bytes.Contains(body, active[:3]) {
			t.Fatalf("%s missing active dash on pairing: %x", kind, body)
		}
		if body := encodeLivingMetadataDirty(e, nil); !bytes.Equal(body, active) {
			t.Fatalf("%s dirty dash = %x", kind, body)
		}
		for frame := 1; frame <= 40; frame++ {
			s.mountJumpFrame(e, kind)
			var want []byte
			if frame == 7 {
				want = []byte{20, 8, 0, 255}
			}
			if body := encodeLivingMetadataDirty(e, nil); !bytes.Equal(body, want) || e.DashCooldown != 40-int32(frame) {
				t.Fatalf("%s frame %d: %x/%d", kind, frame, body, e.DashCooldown)
			}
		}
		if body := encodeLivingMetadata(e, nil); bytes.Contains(body, active[:2]) {
			t.Fatalf("%s paired with cleared dash: %x", kind, body)
		}
	}
}
