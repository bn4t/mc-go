package server

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestWeaponDefaults(t *testing.T) {
	totals := map[weaponSpec]int{}
	for name, spec := range itemWeapons {
		totals[spec]++
		if _, ok := world.ItemID(name); !ok {
			t.Errorf("unknown weapon %q", name)
		}
	}
	if len(totals) != 3 || totals[weaponSpec{1, 0}] != 16 || totals[weaponSpec{2, 0}] != 21 || totals[weaponSpec{2, 5}] != 7 {
		t.Fatalf("weapon defaults %+v", totals)
	}
}

func TestWeaponPatch(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		token, wire string
		present     bool
		spec        weaponSpec
	}{
		{"iron_sword[!weapon]", "01bf0700011d", false, weaponSpec{}},
		{"stick[!weapon]", "01ce070000", false, weaponSpec{}},
		{"stick[weapon={}]", "01ce0701001d0100000000", true, weaponSpec{1, 0}},
		{"iron_sword[weapon={item_damage_per_attack:0}]", "01bf0701001d0000000000", true, weaponSpec{}},
		{"iron_axe[weapon={}]", "01c20701001d0100000000", true, weaponSpec{1, 0}},
		{"iron_axe[weapon={item_damage_per_attack:2,disable_blocking_for_seconds:5}]", "01c2070000", true, weaponSpec{2, 5}},
		{"stick[weapon={item_damage_per_attack:5,disable_blocking_for_seconds:0.125f}]", "01ce0701001d053e000000", true, weaponSpec{5, .125}},
		{"iron_sword[damage=13,weapon={item_damage_per_attack:7}]", "01bf070200030d1d0700000000", true, weaponSpec{7, 0}},
	} {
		t.Run(tc.token, func(t *testing.T) {
			it, _, ok := s.parseItemStack([]string{tc.token}, 1)
			if !ok {
				t.Fatal("parse failed")
			}
			name, _ := world.ItemName(it.ID)
			if v, has := it.weapon(name); has != tc.present || v != tc.spec {
				t.Fatalf("got %+v present %t", v, has)
			}
			var b protocol.Buffer
			writeSlot(&b, it)
			if got := fmt.Sprintf("%x", b.Bytes()); got != tc.wire {
				t.Fatalf("slot %s want %s", got, tc.wire)
			}
			reader := protocol.NewPacketReader(b.Bytes())
			if got, err := readSlot(reader); err != nil || reader.Remaining() != 0 || got != it {
				t.Errorf("wire %v weapon %+v order %x want %x", err, got.Weapon, got.patchOrder, it.patchOrder)
			}
			if got := itemFromNBT(itemNBT(it)); !got.Stackable(it) {
				t.Errorf("native %v returned %+v", itemNBT(it), got.Weapon)
			}
			encoded, err := json.Marshal(it)
			var again ItemStack
			if err != nil || json.Unmarshal(encoded, &again) != nil || !again.Stackable(it) {
				t.Errorf("snapshot %s", encoded)
			}
			plain := ItemStack{ID: it.ID, Count: 1}
			if !it.Stackable(it) || it.Stackable(plain) != (it.Weapon == (WeaponPatch{}) && it.Damage == 0) {
				t.Error("wrong merge identity")
			}
			for _, v := range []int32{775, 776} {
				profile, _ := javaProfileFor(v)
				p := slotTestSession(profile)
				p.server = s
				var slot protocol.Buffer
				slot.Short(36)
				slot.Raw(untrustedSlotForTest(t, profile, it))
				s.handleCreativeSlot(p, protocol.Packet{ID: IDPlayCreativeSlotSB, Data: slot.Bytes()})
				if got := p.stackAt(36); got != it {
					t.Errorf("%d creative weapon %+v order %x want %x", v, got.Weapon, got.patchOrder, it.patchOrder)
				}
			}
		})
	}
}

// Measured with the 26.2 Weapon component codec and CRC32C HashOps.
func TestWeaponPrediction(t *testing.T) {
	for _, v := range []struct {
		cost    int32
		seconds float32
		sum     int32
	}{
		{1, 0, -982207288}, {0, 0, -1681045059}, {2, 0, 1985778652}, {2, 5, -760804091},
		{1, .125, -551835857}, {0, 1.5, -656345462}, {7, .25, -596605953},
		{math.MaxInt32, math.MaxFloat32, 1558958971}, {5, math.SmallestNonzeroFloat32, -463279574},
	} {
		it := ItemStack{ID: world.ItemIDs["stick"], Count: 1, Weapon: WeaponPatch{weaponSpec: weaponSpec{v.cost, v.seconds}, Set: true}}
		p := hashedSlotPrediction{present: true, id: it.ID, count: it.Count, hasPatch: true, checksums: []slotComponentChecksum{{compWeapon, uint32(v.sum)}}}
		if !p.matches(it) {
			t.Errorf("prediction rejected %+v", v)
		}
		it.Weapon.Damage ^= 1
		if p.matches(it) {
			t.Errorf("prediction accepted changed cost %+v", v)
		}
		it.Weapon.Damage = v.cost
		it.Weapon.DisableSeconds = math.Nextafter32(v.seconds, 2)
		if p.matches(it) {
			t.Errorf("prediction accepted changed duration %+v", v)
		}
	}
	it := ItemStack{ID: world.ItemIDs["iron_axe"], Count: 1, Weapon: WeaponPatch{Removed: true}}
	p := hashedSlotPrediction{present: true, id: it.ID, count: it.Count, hasPatch: true, removed: []int32{compWeapon}}
	if !p.matches(it) {
		t.Fatal("missing removal")
	}
	it.Weapon = WeaponPatch{}
	if p.matches(it) {
		t.Fatal("accepted inherited weapon as removed")
	}
}
