package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestEquipmentPrototypes(t *testing.T) {
	if len(equipmentDefaults) != 84 || len(equipmentDefaults) != len(itemEquippable) {
		t.Fatalf("equipment prototypes %d", len(equipmentDefaults))
	}
	for name, e := range equipmentDefaults {
		if itemEquippable[name] != 1 || e.DamageOnHurt != (itemHurtWearExempt[name] == 0) {
			t.Errorf("inconsistent wear for %s", name)
		}
		it := ItemStack{ID: world.ItemIDs[name], Count: 1}
		if it.Empty() {
			t.Fatalf("missing %s", name)
		}
		if msg := it.setEquippable(e.nbtValue()); msg != "" {
			t.Fatalf("%s: %s", name, msg)
		}
		it.normalizeEquippable()
		if it.Equippable != "" {
			t.Errorf("prototype not normalized for %s: %s", name, it.Equippable)
		}
		it.Equippable = equipmentRemoved
		it.normalizeEquippable()
		if _, ok := it.equipment(); ok || it.Equippable != equipmentRemoved {
			t.Errorf("removed component still equipped for %s", name)
		}
		var w protocol.Buffer
		if err := e.write(&w, 776); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		got, err := readEquipmentSpec(protocol.NewPacketReader(w.Bytes()), 776)
		if err != nil || got.patch() != e.patch() {
			t.Errorf("prototype wire mismatch %s: %s (%v)", name, got.patch(), err)
		}
	}
}

func TestEquipmentPatchCreativeAndSave(t *testing.T) {
	host := New("unused")
	defer host.Stop()
	parse := func(token string) ItemStack {
		t.Helper()
		it, reply, ok := host.parseItemStack([]string{token}, 1)
		if !ok {
			t.Fatalf("parse %s: %+v", token, reply)
		}
		return it
	}
	for _, token := range []string{
		`saddle[!equippable]`,
		`saddle[equippable={slot:"saddle"}]`,
		`stone[equippable={slot:"saddle",allowed_entities:"#minecraft:can_equip_saddle"}]`,
		`stone[equippable={slot:"saddle",allowed_entities:["horse","donkey"]}]`,
		`stone[equippable={slot:"saddle",allowed_entities:"minecraft:camel"}]`,
		`stone[equippable={slot:"saddle",allowed_entities:[]}]`,
		`stone[equippable={slot:"saddle",equip_sound:"minecraft:entity.camel.dash",asset_id:"bay",camera_overlay:"shore",allowed_entities:["horse","trader_llama"],dispensable:0b,swappable:0b,damage_on_hurt:0b,equip_on_interact:1b,can_be_sheared:1b,shearing_sound:"minecraft:entity.horse.jump"}]`,
		`stone[equippable={slot:"body",equip_sound:{sound_id:"dock:note"},shearing_sound:{sound_id:"dock:end",range:9.5f}}]`,
		`stone[equippable={slot:"saddle",allowed_entities:["minecraft:horse","horse"]}]`,
		`stone[equippable={slot:"head",equip_sound:{sound_id:"entity.horse.jump",range:-2f}}]`,
		`stone[equippable={slot:"saddle",equip_sound:{sound_id:"dock:bell",range:0}}]`,
	} {
		want := parse(token)
		if want.Equippable == "" {
			t.Fatalf("missing patch %s", token)
		}
		if got := itemFromNBT(itemNBT(want)); got != want {
			t.Errorf("save %s: %s, want %s", token, got.Equippable, want.Equippable)
		}
		for _, number := range []int32{775, 776} {
			profile, _ := javaProfileFor(number)
			sess := slotTestSession(profile)
			sess.server = host
			var body protocol.Buffer
			body.Short(36)
			body.Raw(untrustedSlotForTest(t, profile, want))
			host.handleCreativeSlot(sess, protocol.Packet{ID: IDPlayCreativeSlotSB, Data: body.Bytes()})
			if got := sess.stackAt(36); got != want {
				t.Errorf("creative %d %s: %s, want %s", number, token, got.Equippable, want.Equippable)
			}
		}
	}
	base := parse("stone")
	none := parse("stone[!equippable]")
	saddle := parse(`stone[equippable={slot:"saddle"}]`)
	explicit := parse(`stone[equippable={equip_sound:"item.armor.equip_generic",slot:"saddle",shearing_sound:"item.shears.snip",dispensable:1b}]`)
	if base != none || saddle != explicit || base.Stackable(saddle) {
		t.Fatal("equipment patch identity")
	}
	for _, test := range []struct {
		allowed      string
		horse, camel bool
	}{
		{"", true, true}, {`,allowed_entities:[]`, false, false}, {`,allowed_entities:"horse"`, true, false},
		{`,allowed_entities:["camel"]`, false, true}, {`,allowed_entities:"#can_equip_saddle"`, true, true},
	} {
		it := parse(`stone[equippable={slot:"saddle"` + test.allowed + "}]")
		e, ok := it.equipment()
		if !ok || e.allows("horse") != test.horse || e.allows("camel") != test.camel {
			t.Errorf("filter %s: %+v", test.allowed, e)
		}
	}
}

func TestEquipmentComponentBounds(t *testing.T) {
	var b protocol.Buffer
	e := equipmentDefaults["saddle"]
	if err := e.write(&b, 776); err != nil {
		t.Fatal(err)
	}
	body := b.Bytes()
	for cut := range body {
		if _, err := readEquipmentSpec(protocol.NewPacketReader(body[:cut]), 776); err == nil {
			t.Fatalf("accepted %d/%d bytes", cut, len(body))
		}
	}
	for _, prefix := range [][]byte{{8}, {127}, {255, 255, 255, 255, 15}} {
		raw := append(bytes.Clone(prefix), body[1:]...)
		got, err := readEquipmentSpec(protocol.NewPacketReader(raw), 776)
		if err != nil || got.Slot != "mainhand" {
			t.Errorf("equipment slot %x became %s (%v)", prefix, got.Slot, err)
		}
	}
	for _, bad := range [][]byte{{7, 255, 255, 255, 255, 15}, {7, 71, 2, 1, 'A'}, {7, 71, 0, 0, 1, 254, 255, 255, 255, 7}, {7, 71, 0, 0, 1, 2, 255, 255, 255, 255, 15}} {
		if _, err := readEquipmentSpec(protocol.NewPacketReader(append(bytes.Clone(bad), body...)), 776); err == nil {
			t.Errorf("accepted invalid prefix %x", bad)
		}
	}
}
