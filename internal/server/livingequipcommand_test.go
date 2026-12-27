package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestLivingCommandEquipment(t *testing.T) {
	for _, tc := range []struct {
		kind, item string
		slot       int32
		baby, tame bool
		override   string
		want       bool
	}{
		{"zombie", "stick", itemSlotHead, false, false, "", true},
		{"zombie", "stick", itemSlotChest, false, false, "", false},
		{"zombie", "stone", itemSlotFeet, false, false, "feet", true},
		{"zombie", "wolf_armor", itemSlotBody, false, false, "", true},
		{"armor_stand", "wolf_armor", itemSlotBody, false, false, "", false},
		{"armor_stand", "saddle", itemSlotSaddle, false, false, "", false},
		{"pig", "saddle", itemSlotSaddle, true, false, "", false},
		{"strider", "saddle", itemSlotSaddle, false, false, "", true},
		{"donkey", "saddle", itemSlotSaddle, false, false, "", false},
		{"mule", "saddle", itemSlotSaddle, false, true, "", true},
		{"horse", "saddle", itemSlotSaddle, true, false, "", true},
		{"camel", "saddle", itemSlotSaddle, false, false, "", true},
		{"camel_husk", "saddle", itemSlotSaddle, true, true, "", false},
		{"happy_ghast", "red_harness", itemSlotBody, true, false, "", false},
		{"nautilus", "iron_nautilus_armor", itemSlotBody, false, false, "", false},
		{"zombie_nautilus", "saddle", itemSlotSaddle, false, true, "", true},
		{"sulfur_cube", "stone", itemSlotFeet, false, false, "feet", false},
		{"sulfur_cube", "stone", itemSlotBody, true, false, "", true},
		{"sulfur_cube", "stick", itemSlotBody, true, false, "body", false},
	} {
		e := &Entity{Type: mustEntityType(tc.kind), Baby: tc.baby, Tamed: tc.tame, tamed: tc.tame}
		id, ok := world.ItemIDs[tc.item]
		if !ok {
			t.Fatalf("missing %s", tc.item)
		}
		it := ItemStack{ID: id, Count: 1}
		if tc.override != "" {
			it.Equippable = equipmentSpec{Slot: tc.override, Entities: []string{}}.patch()
		}
		if got := mobEquipmentAccepts(e, tc.slot, it); got != tc.want {
			t.Errorf("%+v accepted %t", tc, got)
		}
		if !mobEquipmentAccepts(e, tc.slot, ItemStack{}) {
			t.Errorf("%+v could not clear", tc)
		}
	}
}
