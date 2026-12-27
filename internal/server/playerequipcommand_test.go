package server

import (
	"bytes"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// All 44 default slot=body entries from the 26.2 item component reports.
// A moss carpet shares the name suffix, but has no equippable component.
func TestPlayerBodySlotFilter(t *testing.T) {
	expected := make(map[string]bool)
	for _, n := range strings.Fields(`
black_carpet black_harness blue_carpet blue_harness
brown_carpet brown_harness copper_horse_armor copper_nautilus_armor
cyan_carpet cyan_harness diamond_horse_armor diamond_nautilus_armor
golden_horse_armor golden_nautilus_armor gray_carpet gray_harness
green_carpet green_harness iron_horse_armor iron_nautilus_armor
leather_horse_armor light_blue_carpet light_blue_harness light_gray_carpet
light_gray_harness lime_carpet lime_harness magenta_carpet
magenta_harness netherite_horse_armor netherite_nautilus_armor orange_carpet
orange_harness pink_carpet pink_harness purple_carpet
purple_harness red_carpet red_harness white_carpet
white_harness wolf_armor yellow_carpet yellow_harness
`) {
		expected[n] = true
	}
	if len(expected) != 44 {
		t.Fatal("body fixture size", len(expected))
	}
	for name, id := range world.ItemIDs {
		item := ItemStack{ID: id, Count: 1}
		if got := commandEquipmentAccepts(itemSlotSaddle, item); got != (name == "saddle") {
			t.Errorf("saddle accepts %s = %v", name, got)
		}
		if got := commandEquipmentAccepts(itemSlotBody, item); got != expected[name] {
			t.Errorf("body accepts %s = %v, want %v", name, got, expected[name])
		}
		delete(expected, name)
	}
	if len(expected) != 0 {
		t.Fatalf("unregistered body items %v", expected)
	}
}

func TestPlayerCommandEquipmentOverrides(t *testing.T) {
	stone := ItemStack{ID: world.ItemIDs["stone"], Count: 1}
	slots := map[int32]string{
		itemSlotFeet: "feet", itemSlotLegs: "legs", itemSlotChest: "chest",
		itemSlotBody: "body", itemSlotSaddle: "saddle",
	}
	for id, name := range slots {
		stone.Equippable = equipmentSpec{Slot: name, Entities: []string{}}.patch()
		for other, otherName := range slots {
			if commandEquipmentAccepts(other, stone) != (other == id) {
				t.Errorf("%s override in %s", name, otherName)
			}
		}
		for _, free := range []int32{itemSlotHead, itemSlotOffhand, itemSlotMainhand, 0} {
			if !commandEquipmentAccepts(free, stone) {
				t.Errorf("%s override rejected by %d", name, free)
			}
		}
	}
	for slot, name := range map[int32]string{
		itemSlotFeet: "iron_boots", itemSlotLegs: "iron_leggings", itemSlotChest: "elytra",
		itemSlotBody: "red_carpet", itemSlotSaddle: "saddle",
	} {
		it := ItemStack{ID: world.ItemIDs[name], Count: 1, Equippable: equipmentRemoved}
		if commandEquipmentAccepts(slot, it) {
			t.Errorf("accepted %s without equipment component", name)
		}
	}
}

func TestPlayerExtraEquipment(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	owner := placeSession(t, s, "ExtraEquipment", 2.5, 70, 3.5)
	target := &dataEntity{sess: owner}
	stack := func(name string, count int32) ItemStack {
		id, ok := world.ItemID(name)
		if !ok {
			t.Fatal(name)
		}
		return ItemStack{ID: id, Count: count}
	}
	body, saddle := stack("red_carpet", 6), stack("saddle", 1)
	for slot, item := range map[int32]ItemStack{itemSlotBody: body, itemSlotSaddle: saddle} {
		if !s.itemAccepts(target, slot, item) || !s.itemAccepts(target, slot, ItemStack{}) || s.itemAccepts(target, slot, stack("paper", 1)) {
			t.Fatalf("slot %d accepted the wrong stacks", slot)
		}
		entry, visible := owner.commandSlotLocked(slot)
		if entry == nil || visible != -1 {
			t.Fatalf("slot %d alias %d", slot, visible)
		}
		*entry = item
	}
	if s.itemAccepts(target, itemSlotSaddle, body) || s.itemAccepts(target, itemSlotBody, saddle) {
		t.Fatal("swapped body and saddle")
	}
	// A new viewer sees both occupied slots. The second slot terminates
	// the packet, including when the equipment is otherwise empty.
	want := protocol.AppendVarInt(nil, owner.entityID.Load())
	want = append(want, 0x86, 6, 0xa3, 4, 0, 0, 7, 1, 0xe1, 6, 0, 0)
	if got := playerPairingEquipment(owner); !bytes.Equal(got, want) {
		t.Fatalf("pairing %x", got)
	}
	p := playerFromDat(playerDatCompound(playerPersist{Body: body, Saddle: saddle}))
	if p.Body != body || p.Saddle != saddle {
		t.Fatalf("native round trip body %v saddle %v", p.Body, p.Saddle)
	}
	if count := s.clearPlayerInventory(owner, "", 0); count != 7 {
		t.Fatalf("count-only clear found %d items", count)
	}
	if count := s.clearPlayerInventory(owner, "", 6); count != 6 || !owner.bodyArmor.Empty() || owner.saddle != saddle {
		t.Fatalf("limited clear %d body %v saddle %v", count, owner.bodyArmor, owner.saddle)
	}
	if count := s.clearPlayerInventory(owner, "saddle", -1); count != 1 || playerPairingEquipment(owner) != nil {
		t.Fatalf("saddle clear %d", count)
	}
}
