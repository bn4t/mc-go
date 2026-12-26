package server

import (
	"slices"
	"testing"
)

func TestTrackerSlotChurn(t *testing.T) {
	var table trackerSlots
	check := func(capacity int, expected ...int32) {
		t.Helper()
		got := table.order()
		if len(table.ids) != capacity || table.count != len(expected) || !slices.Equal(got, expected) {
			t.Fatalf("capacity %d count %d order %v, want %d %v", len(table.ids), table.count, got, capacity, expected)
		}
	}
	// The first cluster wraps from the highest slot back to zero.
	for _, id := range []int32{33, 66, 99, 134, 167, 200} {
		table.add(id)
	}
	check(32, 33, 200, 167, 134, 99, 66)
	table.remove(33)
	table.remove(134)
	table.remove(134)
	table.remove(0)
	check(32, 66, 200, 167, 99)
	for _, id := range []int32{167, 200, 66, 99} {
		table.remove(id)
	}
	check(32)
	// Cross both observed growth thresholds. Verify that removal uses
	// the lower threshold for each shrink.
	for i := int32(1); i <= 57; i++ {
		table.add(i)
		want := 32
		if i > 24 {
			want = 64
		}
		if i > 48 {
			want = 128
		}
		if len(table.ids) != want {
			t.Fatalf("size at %d = %d", i, len(table.ids))
		}
	}
	for i := int32(57); i > 24; i-- {
		table.remove(i)
	}
	if len(table.ids) != 128 {
		t.Fatal("early shrink")
	}
	table.remove(24)
	if len(table.ids) != 64 {
		t.Fatal("missing shrink")
	}
	for i := int32(23); i > 12; i-- {
		table.remove(i)
	}
	if len(table.ids) != 64 {
		t.Fatal("early second shrink")
	}
	table.remove(12)
	if len(table.ids) != 32 {
		t.Fatal("missing second shrink")
	}
	for i := int32(1); i <= 11; i++ {
		table.remove(i)
	}
	check(32)
}

func TestTrackerDimensionMembership(t *testing.T) {
	m := NewManager()
	for range 6 {
		m.Spawn(&Entity{})
	}
	ghost := m.Spawn(&Entity{presenceOnly: true})
	parked := m.Spawn(&Entity{Dormant: true})
	check := func(dim string, want ...int32) {
		t.Helper()
		if got := m.entityTrackerOrder(dim); !slices.Equal(got, want) {
			t.Fatalf("%s order %v, want %v", dim, got, want)
		}
	}
	check(dimOverworld, 2, 6, 4, 1, 3, 5)
	check(dimNether)
	m.SetDimension(4, dimNether)
	check(dimNether, 4)
	if !m.Remove(2) || m.Remove(2) {
		t.Fatal("duplicate removal")
	}
	parked.Dormant = false
	parked.Dim = dimNether
	ghost.Dim = dimNether
	check(dimOverworld, 6, 1, 3, 5)
	check(dimNether, 4, 8)
	var ids []int32
	for _, e := range m.trackerSnapshot() {
		ids = append(ids, e.ID)
	}
	if !slices.Equal(ids, []int32{6, 1, 3, 5, 4, 8}) {
		t.Fatalf("cross-dimension snapshot %v", ids)
	}
	parked.Dormant = true
	check(dimNether, 4)
	if !m.Remove(parked.ID) || !m.Remove(ghost.ID) {
		t.Fatal("failed to remove dormant or hidden entity")
	}
	check(dimOverworld, 6, 1, 3, 5)
	check(dimNether, 4)
}

func TestBoatStepMetadataPhase(t *testing.T) {
	s := simulationTestServer(t)
	s.clock.setFrozen(true)
	entityViewer(t, s, 776, "Measure")
	boat := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: dimOverworld, X: .5, Y: -40, Z: .5, VehDamage: 3, VehHurtTime: 3, vehicleDirty: vehicleDamage | vehicleHurtTime})
	s.clock.mu.Lock()
	s.clock.pacedStep = true
	s.clock.stepRemain = 3
	s.clock.mu.Unlock()
	for n := int32(3); n > 0; n-- {
		s.frozenTrackerStep()
		if boat.vehicleDirty != 0 || boat.VehDamage != float32(n) || boat.VehHurtTime != n {
			t.Fatalf("before %d flags %#x damage %g hurt %d", n, boat.vehicleDirty, boat.VehDamage, boat.VehHurtTime)
		}
		if !s.runPacedStepOwned() {
			t.Fatal("missing step")
		}
		if boat.vehicleDirty != vehicleDamage|vehicleHurtTime || boat.VehDamage != float32(n-1) || boat.VehHurtTime != n-1 {
			t.Fatalf("after %d flags %#x damage %g hurt %d", n, boat.vehicleDirty, boat.VehDamage, boat.VehHurtTime)
		}
	}
	s.frozenTrackerStep()
	if boat.vehicleDirty != 0 || s.runPacedStepOwned() {
		t.Fatal("last update did not flush on the next idle frame")
	}
}
