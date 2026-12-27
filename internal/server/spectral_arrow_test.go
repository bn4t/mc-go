package server

import "testing"

func TestSpectralDurationLoad(t *testing.T) {
	s := simulationTestServer(t)
	e := &Entity{Type: mustEntityType("spectral_arrow"), Dim: dimOverworld}
	for _, tc := range []struct {
		value any
		want  int32
	}{
		{nil, 200}, {int32(0), 0}, {int8(-2), -2}, {int16(22), 22}, {int32(65539), 65539}, {int64(2147483651), -2147483645}, {float32(-0.1), -1}, {2.99, 2}, {"none", 200},
	} {
		s.loadProjectileFlight(e, map[string]any{"Duration": tc.value})
		if got := entitySaveMap(e, s.clock.count, s.entities).m["Duration"]; got != tc.want {
			t.Fatalf("Duration %T(%v) saved %T(%v), want int32(%d)", tc.value, tc.value, got, got, tc.want)
		}
		copy := &Entity{Type: e.Type, Dim: e.Dim}
		s.loadProjectileFlight(copy, entitySaveMap(e, s.clock.count, s.entities).m)
		if copy.spectralDuration() != tc.want {
			t.Fatal(tc, "reload", copy.spectralDuration())
		}
	}
	for _, name := range []string{"arrow", "trident"} {
		p := &Entity{Type: mustEntityType(name), Dim: e.Dim}
		s.loadProjectileFlight(p, map[string]any{"Duration": int32(9)})
		if _, found := entitySaveMap(p, s.clock.count, s.entities).m["Duration"]; found {
			t.Fatal(name, "saved spectral duration")
		}
	}
}

func TestSpectralExpiry(t *testing.T) {
	s := simulationTestServer(t)
	for _, duration := range []int32{-2, -1, 0, 1, 2} {
		s.clock.count = 0
		e := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Dim: dimOverworld, Living: true, Health: 20, MaxHealth: 20})
		e.beginLivingTick()
		s.mobGiveEffect(e, effectGlowing, 0, duration, false)
		s.tickMobEffects(e, false)
		e.syncMobGlow()
		inst, ok := e.Effects[effectGlowing]
		if !ok || e.livingFlags&0x40 == 0 {
			t.Fatal("lost on hit", duration, ok, e.livingFlags)
		}
		if got := mobEffectNBT(effectGlowing, inst, 0)["duration"]; duration == 0 && got != nil || duration != 0 && got != duration {
			t.Fatal(duration, got)
		}
		for i := int32(1); i <= 3; i++ {
			s.frozenMountedEffects(e)
			e.syncMobGlow()
			_, active := e.Effects[effectGlowing]
			want := duration == -1 || duration > i
			if active != want || (e.livingFlags&0x40 != 0) != want {
				t.Fatal("frozen mount", duration, i, active, e.livingFlags)
			}
		}
	}
}

func TestSpectralOutlineSources(t *testing.T) {
	s := simulationTestServer(t)
	e := &Entity{Type: mustEntityType("villager"), Dim: dimOverworld, Living: true, Health: 20, MaxHealth: 20, livingFlags: 0x21, glowTag: true}
	e.syncMobGlow()
	if e.livingFlags != 0x61 || entitySaveMap(e, 0, s.entities).m["Glowing"] != int8(1) {
		t.Fatal("persistent outline")
	}
	e.Effects = map[int32]mobEffectInst{effectGlowing: {expiry: -1}}
	e.glowTag = false
	e.MetaDirty = false
	e.syncMobGlow()
	if _, ok := entitySaveMap(e, 0, s.entities).m["Glowing"]; ok || e.MetaDirty || e.livingFlags != 0x61 {
		t.Fatal("effect must keep outline without saving a tag")
	}
	e.Effects = nil
	e.syncMobGlow()
	if !e.MetaDirty || e.livingFlags != 0x21 {
		t.Fatal("clear preserved unrelated bits", e.livingFlags)
	}
}
