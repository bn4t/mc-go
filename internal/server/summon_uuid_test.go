package server

import "testing"

func TestSummonUUIDAdmission(t *testing.T) {
	s := simulationTestServer(t)
	m := s.entities
	for _, tc := range []struct {
		raw   string
		want  [16]byte
		valid bool
	}{
		{"[I;0,0,0,0]", [16]byte{}, true},
		{"[I;0,0,0,7,8]", [16]byte{15: 7}, true},
		{"[1,2,3,4]", [16]byte{3: 1, 7: 2, 11: 3, 15: 4}, true},
		{"[B;-1b,0b,0b,0b]", [16]byte{255, 255, 255, 255}, true},
		{"[L;0L,0L,0L,4294967297L]", [16]byte{15: 1}, true},
		{"[I;1,2,3]", [16]byte{}, false},
		{`"00000000-0000-0000-0000-000000000001"`, [16]byte{}, false},
	} {
		tag, _, err := parseSNBTTag("{UUID:"+tc.raw+"}", 0)
		if err != nil {
			t.Fatal(err)
		}
		id, ok := tag.summonUUID()
		if id != tc.want || ok != tc.valid {
			t.Fatalf("%s got %x/%v, want %x/%v", tc.raw, id, ok, tc.want, tc.valid)
		}
		e := m.spawnSummoned(tag, &Entity{Type: mustEntityType("oak_boat")})
		if tc.valid && e.UUID != id || !tc.valid && e.UUID == ([16]byte{}) {
			t.Fatalf("%s spawned %x", tc.raw, e.UUID)
		}
		if !m.hasSummonUUID(dimOverworld, e.UUID) || m.hasSummonUUID(dimNether, e.UUID) {
			t.Fatalf("wrong admission scope for %s", tc.raw)
		}
		if !m.Remove(e.ID) || m.hasSummonUUID(dimOverworld, e.UUID) {
			t.Fatalf("registration survived removal for %s", tc.raw)
		}
	}
}
