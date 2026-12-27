package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestBoatSurfaceForces(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dimensionByName(dimOverworld)
	water, _ := world.BlockState("water")
	d.w.SetBlock(world.Pos{X: 4, Y: 134, Z: 8}, water)
	boat := &Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: 4.5, Y: 134.5, Z: 8.5}
	if top, flow := boatWaterLevel(d.w, boat, .6875, 134); top != 134.888885498046875 || flow {
		t.Fatal("top", top, flow)
	}
	if v := s.boatForces(d, boat, .6875, .5625); v[1] != .0019085536858974364 {
		t.Fatal("initial immersion", v)
	}
	boat.NoGravity = true
	if v := s.boatForces(d, boat, .6875, .5625); v[1] != .031908553685897435 {
		t.Fatal("gravity disabled", v)
	}
	boat.Y = 135.25
	boat.MotionX = .125
	boat.NoGravity = false
	boat.MotionY = -.5
	s.boatServerTravel(d, boat)
	if !boat.boatWasAir || boat.Y != 134.71 {
		t.Fatal("approach", boat.boatWasAir, boat.Y)
	}
	dx := boat.MotionX
	s.boatServerTravel(d, boat)
	if boat.boatWasAir || boat.Y != 134.5385 || boat.MotionY != 0 || boat.MotionX != dx || boat.FallDist != 0 {
		t.Fatal("entry", boat.Y, boat.MotionX, boat.MotionY, boat.FallDist)
	}
	s.boatServerTravel(d, boat)
	if boat.Y != 134.53724957932693 || boat.MotionY != -.0012504206730768498 {
		t.Fatal("settle", boat.Y, boat.MotionY)
	}
}

func TestCartWaterStep(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dimensionByName(dimOverworld)
	water, _ := world.BlockState("water")
	d.w.SetBlock(world.Pos{X: 4, Y: 134, Z: 8}, water)
	cart := s.entities.Spawn(&Entity{Type: mustEntityType("minecart"), Dim: dimOverworld, X: 4.5, Y: 134.5, Z: 8.5, MotionZ: .25})
	s.advanceMinecart(cart, "minecart", false)
	if !cart.cartInWater || cart.Z != 8.75 || cart.Y != 134.46 || cart.FallDist != 0 {
		t.Fatal("first step", cart.Z, cart.Y, cart.FallDist)
	}
	s.advanceMinecart(cart, "minecart", false)
	if cart.Z != 8.95 || cart.Y != 134.41700000047683 || cart.MotionY != -.04084999903440476 {
		t.Fatal("second step", cart.Z, cart.Y, cart.MotionY)
	}
	cart.NoGravity = true
	if cart.cartGravity() != 0 {
		t.Fatal("wet gravity disabled")
	}
	cart.Y = 138
	s.advanceMinecart(cart, "minecart", false)
	if cart.cartInWater {
		t.Fatal("still in water")
	}
	cart.NoGravity = false
	if cart.cartGravity() != .04 {
		t.Fatal("dry gravity")
	}
}
