package server

import (
	"slices"
	"testing"
)

func TestVehicleAsSummonedPassenger(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	busy := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Living: true, Dim: dimOverworld, UUID: [16]byte{15: 8}})
	args := []string{"horse", "7", "-59", "8", `{UUID:[I;0,0,0,1],NoAI:1b,Rotation:[31f,-11f],Passengers:[{id:"minecraft:chest_minecart",UUID:[I;0,0,0,7],Rotation:[89f,11f],PortalCooldown:22,Passengers:[{id:bamboo_raft,UUID:[I;0,0,0,8]}]}]}`}
	before := len(s.entities.Live())
	s.runSummon("P", args)
	if len(s.entities.Live()) != before || len(s.pendingSeatChanges) != 0 {
		t.Fatal("duplicate grandchild left part of the ride in the level")
	}
	if !s.entities.Remove(busy.ID) {
		t.Fatal("lost original entity")
	}
	s.runSummon("P", args)
	var mounts []*Entity
	for _, kind := range []string{"horse", "chest_minecart", "bamboo_raft"} {
		var got *Entity
		for _, e := range s.entities.Live() {
			if e.Type != mustEntityType(kind) {
				continue
			}
			if got != nil {
				t.Fatalf("multiple %s", kind)
			}
			got = e
		}
		if got == nil {
			t.Fatalf("no %s", kind)
		}
		mounts = append(mounts, got)
	}
	for i, entity := range mounts {
		if entity.UUID != ([16]byte{15: []byte{1, 7, 8}[i]}) {
			t.Fatalf("node %d UUID %x", i, entity.UUID)
		}
		if entity.ExtraNBT["Passengers"] != nil {
			t.Fatalf("stale saved passengers at %d", i)
		}
		if i == 0 {
			continue
		}
		parent := mounts[i-1]
		if !slices.Equal(parent.Passengers, []int32{entity.ID}) || entity.Riding != parent.ID {
			t.Fatalf("node %d missing bidirectional link", i)
		}
		if _, ok := s.pendingSeatChanges[parent.ID]; !ok {
			t.Fatalf("no list queued for %d", i-1)
		}
	}
	if cart := mounts[1]; cart.Yaw != 0 || cart.Pitch != -11 || cart.PortalCooldown != 22 || cart.CartYawO != 89 {
		t.Fatalf("cart body %v/%v prior %v cooldown %d", cart.Yaw, cart.Pitch, cart.CartYawO, cart.PortalCooldown)
	}
	s.flushSeatChanges()
	if len(s.pendingSeatChanges) != 0 {
		t.Fatal("lists still queued")
	}
}
