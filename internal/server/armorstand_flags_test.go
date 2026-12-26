package server

import "testing"

func TestArmorStandFlagNumbers(t *testing.T) {
	for _, tc := range []struct {
		v    any
		mask int32
		set  bool
	}{
		{nil, 0, false}, {"true", 0, false}, {int8(2), 2, true}, {int16(256), 256, false}, {int32(32768), 32768, false},
		{int64(2147483649), -2147483647, true}, {float32(.99), 0, false}, {float32(-.5), -1, true}, {float64(-8.25), -9, true}, {float64(257.2), 257, true},
	} {
		e := &Entity{Type: mustEntityType("armor_stand")}
		m := map[string]any{}
		for _, k := range []string{"Small", "Marker", "ShowArms", "NoBasePlate", "Invisible", "DisabledSlots"} {
			m[k] = tc.v
		}
		armorStandLoadFields(e, m)
		var flags byte
		if tc.set {
			flags = 0x1d
		}
		if got := encodeArmorStandFlags(e); got != flags || e.DisabledSlots != tc.mask || (e.livingFlags&32 != 0) != tc.set {
			t.Fatalf("%T %v flags %02x invisible %02x mask %d", tc.v, tc.v, got, e.livingFlags, e.DisabledSlots)
		}
		armorStandSavedFields(e, m)
		if _, ok := m["Marker"]; ok != tc.set {
			t.Fatalf("unexpected Marker for %v", tc.v)
		}
		if m["DisabledSlots"] != tc.mask {
			t.Fatalf("saved mask %v for %v", m["DisabledSlots"], tc.v)
		}
	}
}
