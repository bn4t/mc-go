package server

import "testing"

// Use the NoAI piglin from the mounted effect comparisons. Equines can
// independently heal on any frame, even with NoAI, which would make
// an exact health delta ambiguous in both tests.
func TestFrozenMountedEffectsClocks(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.SetFrozen(true)
	s.clock.count = 502
	spawn := func() *Entity {
		return s.entities.Spawn(&Entity{
			Type: mustEntityType("piglin"), Dim: dimOverworld, Living: true, NoAI: true, NoGravity: true, PersistenceRequired: true,
			X: .5, Y: 162, Z: .5, Health: 7, MaxHealth: 32, TickCount: 49,
			Effects: map[int32]mobEffectInst{
				effectRegeneration: {expiry: -1, born: 502},
				0:                  {amplifier: 1, expiry: 504, born: 502, hidden: &mobEffectInst{expiry: 507, born: 502}},
			},
		})
	}
	root, child, sibling, free := spawn(), spawn(), spawn(), spawn()
	root.Passengers = []int32{child.ID, sibling.ID}
	child.Riding = root.ID
	sibling.Riding = root.ID
	frozenScalePlayer(t, s, "EffA", child)
	frozenScalePlayer(t, s, "EffB", child)
	check := func(e *Entity, ticks int32) {
		t.Helper()
		speed, ok := e.Effects[0]
		regen := e.Effects[effectRegeneration]
		wantHealth := float32(7)
		if ticks > 0 {
			wantHealth++
		}
		if e.TickCount != 49+ticks || e.Health != wantHealth || regen.expiry != -1 {
			t.Fatalf("id %d after %d ticks has age %d health %v regeneration %+v", e.ID, ticks, e.TickCount, e.Health, regen)
		}
		if ticks < 2 {
			if !ok || speed.amplifier != 1 || speed.wireRemaining(s.clock.count) != 2-ticks || speed.hidden == nil || speed.hidden.wireRemaining(s.clock.count) != 5-ticks {
				t.Fatalf("id %d ticks %d active %+v hidden %+v", e.ID, ticks, speed, speed.hidden)
			}
		} else if ticks < 5 {
			if !ok || speed.amplifier != 0 || speed.hidden != nil || speed.wireRemaining(s.clock.count) != 5-ticks {
				t.Fatalf("id %d ticks %d resumed %+v", e.ID, ticks, speed)
			}
		} else if ok {
			t.Fatalf("expired speed survived on %d", e.ID)
		}
	}
	for i := int32(1); i <= 5; i++ {
		s.clock.pacedStep = i == 2
		s.frozenMountedScaleCallbacksOwned()
		if s.clock.pacedStep {
			check(root, 1)
			s.clock.count++
			s.mobTickStep()
			s.mobEffectTickStep()
		}
		for _, e := range []*Entity{root, child, sibling} {
			check(e, i)
		}
		if i == 1 {
			check(free, 0)
		} else {
			check(free, 1)
		}
	}
	root.Passengers = nil
	s.frozenMountedScaleCallbacksOwned()
	check(root, 5)
	check(child, 5)
	check(sibling, 5)
}

func TestFrozenMountedEffectPulseBounds(t *testing.T) {
	for _, now := range []int64{0, 498} {
		for _, duration := range []int64{0, 1, 2} {
			s := New("unused")
			t.Cleanup(s.Stop)
			s.SetFrozen(true)
			s.clock.count = now
			e := s.entities.Spawn(&Entity{Type: mustEntityType("piglin"), Dim: dimOverworld, Living: true, NoAI: true, NoGravity: true, Y: 162, Health: 3, MaxHealth: 32, Effects: map[int32]mobEffectInst{
				effectRegeneration: {amplifier: 6, expiry: now + duration, born: now},
			}})
			frozenScalePlayer(t, s, "Pulse", e)
			for step := int64(1); step <= 3; step++ {
				s.frozenMountedScaleCallbacksOwned()
				_, active := e.Effects[effectRegeneration]
				if s.clock.count != now || e.Health != float32(3+min(step, duration)) || active != (step < duration) {
					t.Fatalf("clock %d duration %d step %d health %v effects %+v", now, duration, step, e.Health, e.Effects)
				}
			}
		}
	}
}
