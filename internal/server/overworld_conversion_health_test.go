package server

import "testing"

func TestOverworldConversionHealth(t *testing.T) {
	s := nativeSaveTestServer(t)
	for _, tc := range []struct {
		from, to string
		hp       float32
	}{
		{"piglin", "zombified_piglin", 20},
		{"piglin_brute", "zombified_piglin", 20},
		{"hoglin", "zoglin", 40},
	} {
		e, ok := s.summonMobRaw(s.dims[dimOverworld], tc.from, 1, 2, 1, false, false)
		if !ok {
			t.Fatalf("summon %s", tc.from)
		}
		e.Health = 9
		before := e.UUID
		converted := s.mobConvert(e, tc.to, mobConversion{keepEquipment: true})
		if converted == nil || converted.Type != mustEntityType(tc.to) {
			t.Fatalf("conversion to %s failed", tc.to)
		}
		if converted.Health != tc.hp || converted.MaxHealth != tc.hp || converted.Dying {
			t.Fatalf("%s health %v/%v, dying %v", tc.to, converted.Health, converted.MaxHealth, converted.Dying)
		}
		if _, found := s.entities.GetPtr(e.ID); found || converted.ID == e.ID || converted.UUID == before {
			t.Fatalf("conversion did not replace %s", tc.from)
		}
	}
	if _, ok := freshMobHealth("item"); ok {
		t.Fatal("nonliving entity accepted as a conversion target")
	}
}
