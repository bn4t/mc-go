package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestSlotPredictionPresenceAndIdentity(t *testing.T) {
	// Zero is valid for all three values. Missing components have a different patch.
	for _, tc := range []struct {
		field int32
		stack ItemStack
	}{
		{compMapID, ItemStack{MapID: 1}},
		{compOminousBottleAmplifier, ItemStack{BottleAmpSet: true}},
		{compDyedColor, ItemStack{DyedColorZero: true}},
	} {
		stack := tc.stack
		stack.ID, stack.Count = world.ItemIDs["quartz"], 2
		field := slotComponentChecksum{tc.field, 0x80157da4}
		p := hashedSlotPrediction{id: stack.ID, count: stack.Count, present: true, hasPatch: true, checksums: []slotComponentChecksum{field}}
		if !p.matches(stack) {
			t.Fatalf("missing explicit zero for %d", tc.field)
		}
		for _, alter := range []func(*ItemStack){
			func(it *ItemStack) { it.ID++ },
			func(it *ItemStack) { it.Count++ },
			func(it *ItemStack) { it.Name = "extra" },
			func(it *ItemStack) { it.Contents = new([shulkerSlots]ItemStack) },
			func(it *ItemStack) { *it = ItemStack{ID: it.ID, Count: it.Count} },
		} {
			changed := stack
			alter(&changed)
			if p.matches(changed) {
				t.Fatalf("component %d matched different stack %+v", tc.field, changed)
			}
		}
		p.checksums = append(p.checksums, field)
		if p.matches(stack) {
			t.Fatalf("component %d counted twice", tc.field)
		}
	}
}

func TestSlotPredictionProfiles(t *testing.T) {
	for _, number := range []int32{775, 776} {
		p, ok := javaProfileFor(number)
		if !ok {
			t.Fatalf("missing protocol %d", number)
		}
		id := world.ItemIDs["iron_pickaxe"]
		wire, err := p.projectBuiltinRegistryID("minecraft:item", id)
		if err != nil {
			t.Fatal(err)
		}
		field, err := p.projectBuiltinRegistryID("minecraft:data_component_type", compDamage)
		if err != nil {
			t.Fatal(err)
		}
		var b protocol.Buffer
		b.Bool(true)
		b.VarInt(wire)
		b.VarInt(1)
		b.VarInt(1)
		b.VarInt(field)
		b.Int(282119416)
		b.VarInt(0)
		r := protocol.NewPacketReader(b.Bytes())
		prediction, ok := p.readHashedSlot(r)
		correct := ItemStack{ID: id, Count: 1, Damage: 153}
		if !ok || r.Remaining() != 0 || prediction.matches(correct) != (number == 776) {
			t.Fatalf("prediction protocol %d: %+v", number, prediction)
		}
		correct.Damage++
		if prediction.matches(correct) {
			t.Fatal("matched a different durability")
		}
	}
}
