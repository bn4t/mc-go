package server

import "testing"

func TestPearlEntityOwner(t *testing.T) {
	s := simulationTestServer(t)
	for _, kind := range []string{"villager", "armor_stand", "minecart", "pig", "item", "snowball", "oak_boat", "arrow"} {
		body := kind == "villager" || kind == "pig" || kind == "armor_stand"
		owner := s.entities.Spawn(&Entity{Type: mustEntityType(kind), Dim: dimOverworld, Living: body, Health: 10, MaxHealth: 10, X: 4.5, Y: 136, Z: 14.5, FallDist: 4.5, Yaw: 37, Pitch: 15, MotionX: .125, MotionY: -.0625, MotionZ: .25})
		pearl := &Entity{Type: mustEntityType("ender_pearl"), Dim: dimOverworld, X: 9, Y: 136.5, Z: 8.5, arrowShooter: owner.ID}
		s.enderPearlImpact(pearl, 8.480000019073486, 136.5, 8.5)
		if owner.X != 8.480000019073486 || owner.Y != 136.5 || owner.Z != 8.5 || owner.FallDist != 0 || owner.Yaw != 37 || owner.Pitch != 15 || owner.Health != 10 || !owner.NeedsSync {
			t.Fatal(kind, owner.X, owner.Y, owner.Z, owner.Yaw, owner.Pitch, owner.FallDist, owner.Health, owner.NeedsSync)
		}
		if owner.MotionX != .125 || owner.MotionY != -.0625 || owner.MotionZ != .25 {
			t.Fatal(kind, owner.MotionX, owner.MotionY, owner.MotionZ)
		}
		s.entities.Remove(owner.ID)
	}
}

func TestPearlUnresolvedOwner(t *testing.T) {
	s := simulationTestServer(t)
	pearl := s.entities.Spawn(&Entity{Type: mustEntityType("ender_pearl"), Dim: dimOverworld, X: 9, Y: 136.5, Z: 8.5})
	check := func(owner *Entity) {
		t.Helper()
		x, y, z := owner.X, owner.Y, owner.Z
		s.enderPearlImpact(pearl, 6.5, 136.5, 8.5)
		if owner.X != x || owner.Y != y || owner.Z != z {
			t.Fatal("unexpected teleport", owner.ID)
		}
	}
	check(pearl)
	pearl.arrowShooter = pearl.ID
	check(pearl)
	for _, e := range []*Entity{
		{Type: mustEntityType("pig"), Dim: dimOverworld, Dying: true},
		{Type: mustEntityType("minecart"), Dim: dimOverworld, Dormant: true},
		{Type: mustEntityType("villager"), Dim: "minecraft:the_nether"},
		{Type: EntityTypePlayer, Dim: dimOverworld},
	} {
		o := s.entities.Spawn(e)
		pearl.arrowShooter = o.ID
		check(o)
		s.entities.Remove(o.ID)
		check(o)
	}
}
