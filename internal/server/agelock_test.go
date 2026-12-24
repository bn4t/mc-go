package server

import "testing"

func TestGoldenDandelionAges(t *testing.T) {
	for _, tc := range []struct {
		name       string
		age, reset int32
		already    bool
	}{
		{"goat", -3, -24000, false}, {"cow", -9, -24000, true},
		{"sniffer", -23999, -48000, false}, {"tadpole", 155, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &Entity{Baby: tc.age < 0, Age: tc.age, AgeLocked: tc.already, ForcedAge: 31, NoAI: true}
			if !e.toggleAgeLock(tc.name) || e.AgeLocked == tc.already || e.Age != tc.reset || e.ForcedAge != 31 || e.PersistenceRequired == tc.already || !e.MetaDirty {
				t.Fatalf("first use age %d forced %d locked %t persistent %t dirty %t", e.Age, e.ForcedAge, e.AgeLocked, e.PersistenceRequired, e.MetaDirty)
			}
			e.MetaDirty = false
			for tick := range 40 {
				if e.toggleAgeLock(tc.name) || e.ageLockTicks != uint8(40-tick) || e.MetaDirty {
					t.Fatalf("unexpected effect at tick %d", tick)
				}
				mobAgeFrame(e, tc.name)
			}
			if !e.toggleAgeLock(tc.name) || e.AgeLocked != tc.already || e.Age != tc.reset || e.ForcedAge != 31 || !e.PersistenceRequired || !e.MetaDirty {
				t.Fatalf("second use age %d forced %d locked %t persistent %t dirty %t", e.Age, e.ForcedAge, e.AgeLocked, e.PersistenceRequired, e.MetaDirty)
			}
		})
	}
}

func TestGoldenDandelionExclusions(t *testing.T) {
	for _, name := range []string{"zombie_horse", "skeleton_horse", "villager", "frog", "zombie_nautilus", "zombie", "parrot", "camel_husk"} {
		e := &Entity{Age: -130, Baby: true}
		if e.toggleAgeLock(name) || e.Age != -130 || e.AgeLocked || e.PersistenceRequired || e.ageLockTicks != 0 || e.MetaDirty {
			t.Errorf("changed %s", name)
		}
	}
	for _, age := range []int32{0, 11} {
		e := &Entity{Age: age, AgeLocked: true}
		if e.toggleAgeLock("cow") || e.Age != age || !e.AgeLocked || e.ageLockTicks != 0 || e.MetaDirty {
			t.Errorf("changed adult age %d", age)
		}
	}
}

func TestWanderingTraderAgeFloor(t *testing.T) {
	for _, age := range []int32{-300, 0, 314} {
		if got := loadedMobAge("wandering_trader", age); got != max(age, 0) {
			t.Errorf("trader age %d became %d", age, got)
		}
		if got := loadedMobAge("villager", age); got != age {
			t.Errorf("villager age %d became %d", age, got)
		}
	}
}
