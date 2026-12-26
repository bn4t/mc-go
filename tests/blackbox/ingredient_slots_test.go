package blackbox

import (
	"encoding/hex"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The six cursor patches come from the input pickups in the official
// repair table. Each patch must finish at the next slot boundary.
func TestRecipeIngredientSlotDecoder(t *testing.T) {
	for _, tc := range []struct {
		wire   string
		damage int32
		limits server.ItemLimits
	}{
		{"02b70702010102035002", 80, server.ItemLimits{MaxStackSize: 2, MaxDamage: -1}},
		{"01b707000103", 0, server.ItemLimits{DamageRemoved: true}},
		{"01b707020002f70103e501", 229, server.ItemLimits{MaxDamage: 247}},
		{"01b707020004037c", 124, server.ItemLimits{Unbreakable: true}},
		{"01ce070300010102640300", 0, server.ItemLimits{MaxStackSize: 1, MaxDamage: 100, ZeroDamage: true}},
		{"01ce07020001010264", 0, server.ItemLimits{MaxStackSize: 1, MaxDamage: 100}},
	} {
		raw, err := hex.DecodeString(tc.wire)
		if err != nil {
			t.Fatal(err)
		}
		for end := 0; end < len(raw); end++ {
			if _, err := readSlotBB(protocol.NewPacketReader(raw[:end])); err == nil {
				t.Fatalf("%s accepted prefix %d", tc.wire, end)
			}
		}
		r := protocol.NewPacketReader(append(raw, 0))
		it, err := readSlotBB(r)
		if err != nil || it.Damage != tc.damage || it.Limits != tc.limits || r.Remaining() != 1 {
			t.Errorf("%s damage %d limits %+v trailing %d err %v", tc.wire, it.Damage, it.Limits, r.Remaining(), err)
		}
	}
}
