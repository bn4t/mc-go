package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestBeaconRejectedSelectionCleanup(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	a := placeSession(t, s, "Denied", 6.5, 4, 8.5)
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	containerPlace(t, s, "beacon", pos)
	be := a.dimension().beacons[pos]
	be.levels = 4
	be.primary = "haste"
	s.openContainer(a, pos)
	w := a.window
	ingot := ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 1}
	cursor := ingot.withCount(4)
	w.container.slots[0] = ingot
	a.carriedMuSet(cursor)
	submit := func(primary, secondary string) {
		var b protocol.Buffer
		for _, effect := range []string{primary, secondary} {
			id, ok := MobEffectID(effect)
			b.Bool(ok)
			if ok {
				b.VarInt(id)
			}
		}
		s.handleSetBeacon(a, protocol.Packet{ID: IDPlaySetBeaconSB, Data: b.Bytes()})
	}
	for _, secondary := range []string{"speed", "haste", "jump_boost", "resistance", "strength"} {
		submit("", secondary)
		if a.window != w || a.left || a.carriedBuffer() != cursor || w.container.slots[0] != ingot || be.primary != "haste" || be.secondary != "" {
			t.Fatalf("secondary %s changed the menu", secondary)
		}
	}
	submit("haste", "jump_boost")
	if !a.left || a.window != nil || !a.carriedBuffer().Empty() || !w.container.slots[0].Empty() || a.disconnectSnapshot == nil || !a.disconnectSnapshot.Carried.Empty() {
		t.Fatal("player or transient inventory survived rejection")
	}
	if be.primary != "haste" || be.secondary != "" {
		t.Fatalf("invalid powers applied: %+v", be)
	}
	// The transport will still run the disconnect callback.
	s.untrack(a)
	dropped := map[int32]int{}
	for _, e := range s.entities.All() {
		if e.Type != mustEntityType("item") {
			continue
		}
		if e.Item.ID != ingot.ID || e.X != 6.5 || e.Z != 8.5 || e.PickupDelay != 40 || e.HasThrowerUUID || e.Thrower != 0 || e.HasOwner {
			t.Fatalf("unexpected anonymous return %v x%d delay %d", e.Item.ID, e.Item.Count, e.PickupDelay)
		}
		dropped[e.Item.Count]++
	}
	if len(dropped) != 2 || dropped[1] != 1 || dropped[4] != 1 {
		t.Fatalf("wrong cleanup drops %v", dropped)
	}
}
