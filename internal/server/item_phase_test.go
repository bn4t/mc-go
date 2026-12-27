package server

import (
	"bytes"
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestHopperCollisionSurfaces(t *testing.T) {
	s := nativeSaveTestServer(t)
	d := s.dims[dimOverworld]
	hopper, ok := world.BlockState("hopper")
	if !ok {
		t.Fatal("missing hopper")
	}
	d.w.SetBlock(world.Pos{}, hopper)
	for _, tc := range []struct {
		label                      string
		x, y, dx, dy, wantX, wantY float64
		ground                     bool
	}{
		{"bowl", .5, 1.25, 0, -1.25, .5, 11.0 / 16, true},
		{"rim", .24999, 1.25, 0, -1.25, .24999, 1, true},
		{"outlet", .5, -.5, 0, 1.25, .5, -.25, false},
		{"neck", -.25, .25, 1.5, 0, .125, .25, false},
		{"underside", .125, -.5, 0, 1.25, .125, .375, false},
	} {
		e := &Entity{Dim: dimOverworld, Type: mustEntityType("item"), NoGravity: true, X: tc.x, Y: tc.y, Z: .5, MotionX: tc.dx, MotionY: tc.dy}
		s.entityMove(e, d.w, .125, .25, tc.dx, tc.dy, 0, .04, float64(float32(.98)), false)
		if e.X != tc.wantX || e.Y != tc.wantY || e.Grounded != tc.ground || math.Float64bits(e.MotionX) != 0 || math.Float64bits(e.MotionY) != 0 {
			t.Errorf("%s at %g %g, ground %t, motion %g %g", tc.label, e.X, e.Y, e.Grounded, e.MotionX, e.MotionY)
		}
	}
}

func TestRestingItemTickCount(t *testing.T) {
	s := nativeSaveTestServer(t)
	d := s.dims[dimOverworld]
	d.w.SetBlock(world.Pos{}, world.Stone)
	e := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("item"), Item: ItemStack{ID: world.ItemIDs["stone"], Count: 1}, X: .5, Y: 1, Z: .5, ItemAge: -32768, PickupDelay: 32767})
	for tick := int32(1); tick <= 13; tick++ {
		s.itemTickStep()
		phase := min(tick-1, (tick+e.ID)%4)
		if e.TickCount != tick || e.ItemAge != -32768 || e.Y != 1 || !e.Grounded || math.Abs(e.MotionY+.04*float64(phase)) > 1e-12 {
			t.Fatalf("step %d runtime %d age %d y %g vy %g ground %t", tick, e.TickCount, e.ItemAge, e.Y, e.MotionY, e.Grounded)
		}
	}
}

func TestItemMergeSchedule(t *testing.T) {
	s := nativeSaveTestServer(t)
	add := func(x, y float64, age int32, delay int) *Entity {
		return s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("item"), Item: ItemStack{ID: world.ItemIDs["stone"], Count: 2}, X: x, Y: y, Z: 1, ItemAge: age, PickupDelay: delay, NoGravity: true})
	}
	older, later := add(1, 2, 39, 80), add(1, 2, 17, 100)
	pinned := add(1, 2, -32768, 0)
	edge := add(1, 2.25, 10, 0)
	owner := add(1, 2, 0, 0)
	owner.HasOwner = true
	owner.Owner[0] = 3
	for i := range 39 {
		s.itemTickStep()
		if older.Item.Count != 2 || later.Item.Count != 2 {
			t.Fatalf("pair merged at step %d", i+1)
		}
	}
	s.itemTickStep()
	if _, ok := s.entities.GetPtr(older.ID); ok || later.Item.Count != 4 || later.ItemAge != 57 || later.PickupDelay != 60 {
		t.Fatalf("tie winner %d age %d delay %d, first still present %v", later.Item.Count, later.ItemAge, later.PickupDelay, ok)
	}
	if !bytes.Equal(later.dataSync, []byte{8, 7, 4, 1, 0, 0, 0xff}) {
		t.Fatalf("pending survivor stack %x", later.dataSync)
	}
	for _, drop := range []*Entity{pinned, edge, owner} {
		if drop.Item.Count != 2 {
			t.Fatalf("unrelated drop %d count %d", drop.ID, drop.Item.Count)
		}
	}
	s.itemTickStep()
	if later.dataSync != nil || later.ItemAge != 58 {
		t.Fatal("delayed survivor update not flushed")
	}
}
