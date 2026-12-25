package server

import "testing"

// The mount checks game age. The rider's remaining duration uses
// effect time, which advances independently while the world is frozen.
func TestNautilusRiderClock(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.setGameTimeBase(39)
	mount := s.entities.Spawn(&Entity{Type: mustEntityType("zombie_nautilus"), Dim: dimOverworld, Living: true, NoGravity: true, NoAI: true, X: .5, Y: 162, Z: .5})
	driver := frozenScalePlayer(t, s, "Jet", mount)
	rider := s.findPlayerByNameOwned("Jet").java
	s.SetFrozen(true)
	check := func(remaining int64, flags byte) {
		t.Helper()
		inst, ok := sessEffect(rider, effectNautilusBreath, rider.effectNow())
		if remaining == 0 {
			if ok {
				t.Fatalf("unexpected effect %+v", inst)
			}
			return
		}
		if !ok || inst.expiry-rider.effectNow() != remaining || inst.flags != flags || inst.amplifier != 0 {
			t.Fatalf("effect %+v at %d want %d ticks flags %x", inst, rider.effectNow(), remaining, flags)
		}
	}
	// A stale link in either direction cannot confer the effect.
	mount.Passengers = []int32{driver.ID + 1, driver.ID}
	s.beginPlayerEffects()
	check(0, 0)
	mount.Passengers = []int32{driver.ID}
	mount.Dormant = true
	s.beginPlayerEffects()
	check(0, 0)
	mount.Dormant = false
	s.beginPlayerEffects()
	check(59, 15)
	s.beginPlayerEffects()
	check(58, 15)
	s.clock.count++
	s.compensateFrozenPlayerEffectStep()
	check(58, 15)
	for range 3 {
		s.beginPlayerEffects()
		check(59, 7)
	}
	rider.riding.Store(0)
	for range 58 {
		s.beginPlayerEffects()
	}
	check(1, 7)
	s.beginPlayerEffects()
	check(0, 0)
}
