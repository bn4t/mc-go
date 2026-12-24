package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestNautilusControl(t *testing.T) {
	s := New("unused")
	for _, kind := range []string{"nautilus", "zombie_nautilus"} {
		e := &Entity{Type: mustEntityType(kind), Passengers: []int32{31}}
		if mountCap(kind) != 1 || s.mountAllowed(kind, e) {
			t.Fatalf("%s allowed a wild rider", kind)
		}
		e.tamed = true
		if !s.mountAllowed(kind, e) {
			t.Fatalf("%s required a saddle to board", kind)
		}
		e.Baby = true
		if s.mountAllowed(kind, e) {
			t.Fatalf("%s baby took a rider", kind)
		}
		e.Baby = false
		turnNautilus(e, 31, 121, 32)
		e.SaddleItem = ItemStack{ID: world.ItemIDs["saddle"], Count: 1}
		turnNautilus(e, 32, 121, 32)
		if e.Yaw != 0 || e.Pitch != 0 {
			t.Fatal("turned without saddle or controlling rider")
		}
		// A player facing 121 degrees turns right across the signed
		// angle boundary. The animal follows the shorter arc.
		for i, v := range []struct{ yaw, pitch, wantYaw float32 }{
			{121, 32, 60.5}, {121, 32, 90.75}, {121, 32, 105.875}, {121, 32, 113.4375},
			{-102, -20, 185.71875}, {-102, -20, 221.859375},
		} {
			turnNautilus(e, 31, v.yaw, v.pitch)
			if e.Yaw != v.wantYaw || e.Pitch != v.pitch/2 || e.HeadYaw != e.Yaw {
				t.Fatalf("%s turn %d body %g %g head %g", kind, i, e.Yaw, e.Pitch, e.HeadYaw)
			}
		}
	}
}
