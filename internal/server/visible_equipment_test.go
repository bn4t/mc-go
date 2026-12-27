package server

import (
	"fmt"
	"testing"
)

// Compare the allocation-free preflight with eight full stack
// comparisons. Include the command-only slots and hand selection.
func TestVisibleEquipmentPreflight(t *testing.T) {
	q := &Session{}
	check := func(name string) {
		t.Helper()
		expected := true
		for _, v := range playerEquipment(q) {
			expected = expected && equipMatch(v.stack, q.lastEquip[v.slot])
		}
		if got := q.visibleEquipmentUnchanged(); got != expected {
			t.Fatalf("%s changed=%t, want %t", name, !got, !expected)
		}
	}
	save := func() {
		for _, v := range playerEquipment(q) {
			q.lastEquip[v.slot] = v.stack
		}
	}
	check("empty")
	slots := [playerEquipmentCount]*ItemStack{
		&q.inv[invSlotForHotbar(0)], &q.inv[slotOffhand],
		&q.inv[slotArmorStart+3], &q.inv[slotArmorStart+2],
		&q.inv[slotArmorStart+1], &q.inv[slotArmorStart],
		&q.bodyArmor, &q.saddle,
	}
	for slot, ptr := range slots {
		*ptr = ItemStack{ID: 1, Count: int32(slot + 1)}
		if p := playerEquipment(q)[slot]; int(p.slot) != slot || p.stack.Count != int32(slot+1) {
			t.Fatal("slot order", slot)
		}
		check(fmt.Sprint("insert ", slot))
		if q.visibleEquipmentUnchanged() {
			t.Fatal("missed occupied slot", slot)
		}
		save()
		check(fmt.Sprint("retained ", slot))
		ptr.Count++
		check(fmt.Sprint("count ", slot))
		save()
		ptr.patchOrder = "ignored ordering"
		check(fmt.Sprint("components ", slot))
	}
	q.held.Store(3)
	check("new hand")
	save()
	q.held.Store(11)
	check("missing")
	q.held.Store(0)
	save()
	for _, a := range []ItemStack{{ID: 1}, {Count: 4}, {ID: 1, Count: -1}, {}} {
		q.bodyArmor = a
		check("empty representation")
		save()
	}
}

func BenchmarkStableEquipment(t *testing.B) {
	q := &Session{}
	t.ReportAllocs()
	for t.Loop() {
		if !q.visibleEquipmentUnchanged() {
			t.Fatal("changed")
		}
	}
}
