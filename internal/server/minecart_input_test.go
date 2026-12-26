package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestFrozenMinecartInput(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	s.SetFrozen(true)
	rail, ok := world.WithProperty(world.BlockStateMust("powered_rail"), "shape", "east_west")
	if !ok {
		t.Fatal("rail shape")
	}
	s.world.SetBlock(world.Pos{X: 0, Y: 162, Z: 0}, rail)
	cart := s.entities.Spawn(&Entity{Type: mustEntityType("minecart"), Dim: dimOverworld, X: .5, Y: 162, Z: .5, VehHurtTime: 3, VehDamage: 4})
	s.frozenMountedScaleCallbacksOwned()
	if cart.Y != 162 || cart.VehHurtTime != 3 || cart.VehDamage != 4 {
		t.Fatal("empty cart advanced")
	}
	rider := frozenScalePlayer(t, s, "Drive", cart)
	driver := s.sessionByEntityID(rider.ID)
	if driver == nil {
		t.Fatal("missing rider")
	}
	driver.setPos(.5, 162, .5, -90, 0, true)
	driver.moveInputZ = 1
	s.frozenMountedScaleCallbacksOwned()
	check := func(x, velocity float64, hurt int32) {
		t.Helper()
		if math.IsNaN(cart.X) || math.IsNaN(cart.MotionX) || math.Abs(cart.X-x) > 1e-13 || math.Abs(cart.MotionX-velocity) > 1e-14 || cart.Y != 162.0625 || cart.Z != .5 || cart.MotionY != 0 || cart.MotionZ != 0 || cart.VehHurtTime != hurt || cart.VehDamage != float32(hurt+1) {
			t.Fatalf("cart (%g,%g,%g), motion (%g,%g,%g), hurt %d damage %g", cart.X, cart.Y, cart.Z, cart.MotionX, cart.MotionY, cart.MotionZ, cart.VehHurtTime, cart.VehDamage)
		}
	}
	check(.50075, .000997, 2)
	if cart.SyncCount != 0 || cart.vehicleDirty != vehicleHurtTime|vehicleDamage {
		t.Fatalf("tracker count %d dirty fields %b", cart.SyncCount, cart.vehicleDirty)
	}
	// A paced step invokes both passes. Only the world pass moves the cart.
	s.clock.mu.Lock()
	s.clock.pacedStep = true
	s.clock.mu.Unlock()
	s.frozenMountedScaleCallbacksOwned()
	check(.50075, .000997, 2)
	s.vehicleTickStep()
	s.minecartTickStep()
	check(.50224775, .001991009, 1)
	s.clock.mu.Lock()
	s.clock.pacedStep = false
	s.clock.mu.Unlock()
	if s.releaseSeat(driver) != cart || rider.Riding != 0 || len(cart.Passengers) != 0 {
		t.Fatal("stale mount")
	}
	s.frozenMountedScaleCallbacksOwned()
	check(.50224775, .001991009, 1)
}
