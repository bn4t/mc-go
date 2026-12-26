package server

import (
	"encoding/json"
	"fmt"
	"testing"

	"mc-go/internal/protocol"
)

func TestItemLimits(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		token, wire  string
		stack, limit int32
		wear         bool
	}{
		{"iron_sword[!damage]", "01bf07000103", 1, 250, false},
		{"stick[!damage]", "01ce070000", 64, 0, false},
		{"iron_sword[damage=0]", "01bf070000", 1, 250, true},
		{"stick[damage=0]", "01ce0701000300", 64, 0, false},
		{"iron_sword[damage=999]", "01bf07010003e707", 1, 250, true},
		{"iron_sword[damage=2147483647]", "01bf07010003ffffffff07", 1, 250, true},
		{"stick[max_damage=1,max_stack_size=1]", "01ce07020002010101", 1, 1, false},
		{"stick[!max_stack_size,max_damage=16]", "01ce070101021001", 1, 16, false},
		{"stick[!max_stack_size]", "01ce07000101", 1, 0, false},
		{"stick[max_stack_size=64]", "01ce070000", 64, 0, false},
		{"stick[max_stack_size=99]", "01ce0701000163", 99, 0, false},
		{"iron_sword[max_damage=2147483647]", "01bf07010002ffffffff07", 1, 2147483647, true},
		{"iron_sword[!max_damage]", "01bf07000102", 1, 0, false},
		{"iron_sword[!max_damage,max_stack_size=99]", "01bf070101016302", 99, 0, false},
		{"iron_sword[!max_stack_size]", "01bf07000101", 1, 250, true},
		{"iron_sword[max_damage=250]", "01bf070000", 1, 250, true},
		{"iron_sword[max_damage=10,damage=11]", "01bf070200020a030b", 1, 10, true},
		{"stick[unbreakable={}]", "01ce07010004", 64, 0, false},
		{"iron_sword[unbreakable={}]", "01bf07010004", 1, 250, false},
		{"iron_sword[unbreakable={show_in_tooltip:0b}]", "01bf07010004", 1, 250, false},
		{"iron_sword[!unbreakable]", "01bf070000", 1, 250, true},
		{"iron_sword[!damage,!max_damage,!max_stack_size]", "01bf070003030201", 1, 0, false},
		{"stick[max_stack_size=1,max_damage=4,damage=0]", "01ce070300010102040300", 1, 4, true},
		{"stick[max_damage=4,max_stack_size=1,damage=4]", "01ce070300020401010304", 1, 4, true},
		{"iron_sword[!max_damage,damage=0]", "01bf07000102", 1, 0, false},
		{"stick[damage=2147483647]", "01ce07010003ffffffff07", 64, 0, false},
		{"iron_sword[max_damage=13.2f]", "01bf070100020d", 1, 13, true},
		{"saddle[max_damage=17]", "01e10601000211", 1, 17, false},
		{"iron_sword[max_stack_size=1,max_damage=250,damage=0]", "01bf070000", 1, 250, true},
		{"iron_sword[!max_stack_size,!damage]", "01bf0700020103", 1, 250, false},
		{"stick[!max_damage]", "01ce070000", 64, 0, false},
		{"stick[!unbreakable]", "01ce070000", 64, 0, false},
		{"stick[unbreakable={show_in_tooltip:false},max_stack_size=1,max_damage=2,damage=0,weapon={}]", "01ce070500040101020203001d0100000000", 1, 2, false},
		{"iron_sword[!max_stack_size,max_damage=12,damage=999]", "01bf070201020c03e70701", 1, 12, true},
		{"iron_sword[!max_damage,damage=999]", "01bf07010103e70702", 1, 0, false},
		{"stick[damage=4294967296L]", "01ce0701000300", 64, 0, false},
		{"iron_sword[!damage,unbreakable={},!max_damage]", "01bf070102040302", 1, 0, false},
		{"iron_sword[damage=1,unbreakable={},weapon={item_damage_per_attack:2}]", "01bf0703000301041d0200000000", 1, 250, false},
		{"iron_sword[!weapon,!max_damage,!damage,!max_stack_size,!unbreakable,!repair_cost]", "01bf0700051d02030113", 1, 0, false},
		{"iron_sword[!max_damage,damage=3,!max_stack_size,!weapon,glider={}]", "01bf07020303032202011d", 1, 0, false},
		{"iron_sword[damage=0,unbreakable={},weapon={item_damage_per_attack:0}]", "01bf070200041d0000000000", 1, 250, false},
		{"book[max_stack_size=1,max_damage=12,damage=0,unbreakable={}]", "01a20804000101020c030004", 1, 12, false},
		{"wooden_sword[!damage,max_damage=500]", "01ab07010102f40303", 1, 500, false},
	} {
		t.Run(tc.token, func(t *testing.T) {
			it, _, ok := s.parseItemStack([]string{tc.token}, 1)
			if !ok {
				t.Fatal("parse failed")
			}
			if n, wear := it.wearLimit(); it.stackLimit() != tc.stack || n != tc.limit || wear != tc.wear {
				t.Fatalf("stack %d damage %d wear %t", it.stackLimit(), n, wear)
			}
			var b protocol.Buffer
			writeSlot(&b, it)
			if got := fmt.Sprintf("%x", b.Bytes()); got != tc.wire {
				t.Fatalf("slot %s want %s", got, tc.wire)
			}
			check := func(path string, got ItemStack, order bool) {
				t.Helper()
				// Packets group additions and removals. Their interleaving in
				// the original command is unobservable to the slot decoder.
				if order {
					var out protocol.Buffer
					writeSlot(&out, got)
					if encoded := fmt.Sprintf("%x", out.Bytes()); encoded != tc.wire {
						t.Errorf("%s re-encoded %s want %s", path, encoded, tc.wire)
					}
				}
				if got.Count != it.Count || !got.Stackable(it) {
					t.Errorf("%s damage %d limits %+v order %x want %d %+v order %x", path, got.Damage, got.Limits, got.patchOrder, it.Damage, it.Limits, it.patchOrder)
				}
			}
			reader := protocol.NewPacketReader(b.Bytes())
			got, err := readSlot(reader)
			if err != nil || reader.Remaining() != 0 {
				t.Fatalf("read slot %v remaining %d", err, reader.Remaining())
			}
			check("slot", got, true)
			check("native", itemFromNBT(itemNBT(it)), false)
			data, err := json.Marshal(it)
			var snapshot ItemStack
			if err != nil || json.Unmarshal(data, &snapshot) != nil {
				t.Fatalf("snapshot %s %v", data, err)
			}
			check("snapshot", snapshot, false)
			plain := ItemStack{ID: it.ID, Count: 1}
			if plain.Stackable(it) != (tc.wire == "01bf070000" || tc.wire == "01ce070000") {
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
				check(fmt.Sprintf("creative %d", v), p.stackAt(36), true)
			}
		})
	}
}

// Signed 32-bit results measured with the 26.2 integer and unit codecs
// using the protocol's CRC32C HashOps.
func TestItemLimitsPrediction(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	signed := func(n int32) uint32 { return uint32(n) }
	for _, tc := range []struct {
		token   string
		values  []slotComponentChecksum
		removed []int32
	}{
		{"stick[damage=0]", []slotComponentChecksum{{compDamage, signed(-2146075228)}}, nil},
		{"stick[max_stack_size=1,max_damage=12,damage=7,unbreakable={}]", []slotComponentChecksum{{compMaxDamage, 225652657}, {compDamage, signed(-1726626450)}, {compMaxStackSize, 1565579036}, {compUnbreakable, signed(-982207288)}}, nil},
		{"iron_sword[max_stack_size=99,!max_damage,damage=999]", []slotComponentChecksum{{compMaxStackSize, signed(-1632321551)}, {compDamage, 1561888590}}, []int32{compMaxDamage}},
		{"iron_sword[!damage,!max_damage,!max_stack_size]", nil, []int32{compMaxDamage, compMaxStackSize, compDamage}},
		{"iron_sword[damage=2147483647]", []slotComponentChecksum{{compDamage, signed(-1250168092)}}, nil},
	} {
		it, _, ok := s.parseItemStack([]string{tc.token}, 1)
		if !ok {
			t.Fatal(tc.token)
		}
		p := hashedSlotPrediction{present: true, id: it.ID, count: 1, hasPatch: true, checksums: tc.values, removed: tc.removed}
		if !p.matches(it) {
			t.Errorf("%s rejected exact prediction", tc.token)
		}
		for i := range p.checksums {
			p.checksums[i].value ^= 1
			if p.matches(it) {
				t.Errorf("%s accepted wrong value %d", tc.token, i)
			}
			p.checksums[i].value ^= 1
		}
		for i := range p.removed {
			old := p.removed[i]
			p.removed[i] = compUnbreakable
			if p.matches(it) {
				t.Errorf("%s accepted wrong removal %d", tc.token, i)
			}
			p.removed[i] = old
		}
		if p.matches(ItemStack{ID: it.ID, Count: 1}) {
			t.Errorf("%s matched bare item", tc.token)
		}
	}
}

func TestCreativeCountBounds(t *testing.T) {
	profile, _ := javaProfileFor(776)
	for _, id := range []int32{0, 1} {
		for _, count := range []int32{-2147483648, -1, 0, 1, 65, 99, 100, 127, 128, 2147483647} {
			var body protocol.Buffer
			body.VarInt(count)
			if count > 0 {
				body.VarInt(id)
				body.VarInt(0)
				body.VarInt(0)
			}
			r := protocol.NewPacketReader(body.Bytes())
			out, err := profile.projectCreativeStack(r)
			if id != 0 && count > 99 {
				if err == nil {
					t.Errorf("accepted nonempty count %d", count)
				}
				continue
			}
			if err != nil || r.Remaining() != 0 {
				t.Fatalf("item %d count %d projection %v trailing %d", id, count, err, r.Remaining())
			}
			decoded := protocol.NewPacketReader(out.Bytes())
			it, err := readCanonicalSlot(decoded, 0)
			empty := id == 0 || count <= 0
			if err != nil || decoded.Remaining() != 0 || it.Empty() != empty || !empty && it.Count != count {
				t.Errorf("item %d count %d got %d x %d trailing %d error %v", id, count, it.Count, it.ID, decoded.Remaining(), err)
			}
		}
	}
}
