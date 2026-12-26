package server

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestBeeItemTemplates(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, name := range []string{"bee_nest", "beehive", "stone"} {
		for _, inner := range []bool{false, true} {
			for _, value := range []string{"", "[]", `[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600}]`, `[{entity_data:{id:"bee",Age:-12,HasNectar:1b,extra:{a:4}},ticks_in_hive:2,min_ticks_in_hive:300},{entity_data:{id:"cow"},ticks_in_hive:-1,min_ticks_in_hive:4}]`} {
				key, tag := "minecraft:bees", value
				input := name + "[bees=" + value + "]"
				if value == "" {
					key, tag = "!minecraft:bees", "{}"
					input = name + "[!bees]"
				}
				if inner {
					input = `chest[container=[{slot:0,item:{id:"` + name + `",components:{"` + key + `":` + tag + `}}}]]`
				}
				stack, _, ok := s.parseItemStack([]string{input}, 1)
				if !ok {
					t.Fatalf("rejected %s", input)
				}
				it := stack
				if inner {
					it = stack.containedAt(0)
				}
				removed := value == "" && (inner || name != "stone")
				present := value != "" && (inner || name == "stone" || value != "[]")
				if it.BeesRemoved != removed || it.hasBeeRecords() != present {
					t.Fatalf("%s present=%v removed=%v", input, it.hasBeeRecords(), it.BeesRemoved)
				}
				if !inner && itemComponentPresent(it.ID, beesComponent, itemComponentsNBT(it)) != (value != "") {
					t.Fatalf("component presence %s", input)
				}
				if got := itemFromNBT(itemNBT(stack)); !samePickItem(got, stack) {
					t.Fatalf("native %s got %v want %v", input, itemNBT(got), itemNBT(stack))
				}
				for _, version := range []int32{775, 776} {
					profile, _ := javaProfileFor(version)
					var b protocol.Buffer
					if err := profile.writeSlot(&b, stack); err != nil {
						t.Fatal(err)
					}
					for _, framed := range []bool{false, true} {
						raw := b.Bytes()
						if framed {
							raw = untrustedSlotForTest(t, profile, stack)
						}
						r := protocol.NewPacketReader(raw)
						got, err := profile.readSlotInput(r, framed)
						if err != nil || r.Remaining() != 0 || !samePickItem(got, stack) {
							t.Fatalf("%s v%d framed=%v got %v err=%v", input, version, framed, itemNBT(got), err)
						}
					}
				}
			}
		}
	}
}

func TestBeeItemIdentity(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	stack := func(record string) ItemStack {
		v, _, ok := s.parseItemStack([]string{"beehive[bees=[" + record + "]]"}, 1)
		if !ok {
			t.Fatal(record)
		}
		return v
	}
	base := stack(`{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600}`)
	legacy := ItemStack{ID: world.ItemIDs["beehive"], Count: 1, Bees: 1}
	if !base.Stackable(legacy) || !samePickItem(base, legacy) || base.BeeData != "" {
		t.Fatal("count-only stack changed")
	}
	for _, v := range []string{`{entity_data:{id:"cow"},ticks_in_hive:0,min_ticks_in_hive:600}`, `{entity_data:{id:"bee",Age:-1},ticks_in_hive:0,min_ticks_in_hive:600}`, `{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:600}`, `{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:601}`} {
		it := stack(v)
		if it.Bees != 1 || it.BeeData == "" || it.Stackable(base) || samePickItem(base, it) || jukeboxSameDisc(base, it) {
			t.Fatalf("lost occupant identity %s", v)
		}
		before := itemNBT(it)
		list := it.beeRecords()
		list.Items[0].(map[string]any)["entity_data"].(map[string]any)["id"] = "minecraft:pig"
		if !reflect.DeepEqual(before, itemNBT(it)) {
			t.Fatal("changed through decoded alias")
		}
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		var got ItemStack
		if err := json.Unmarshal(raw, &got); err != nil || !samePickItem(got, it) {
			t.Fatalf("json %s %v", v, err)
		}
	}
}

func TestBeeItemBounds(t *testing.T) {
	for _, values := range [][]int32{{-1}, {1025}, {1}, {1, -1}, {1, 9999}, {1, 11, 0}, {1, 11, 10, 0, 3}, {2, 11, 10, 0, 0, 1}} {
		var b protocol.Buffer
		for _, v := range values {
			b.VarInt(v)
		}
		it := ItemStack{Bees: 1}
		if err := readSlotComponent(protocol.NewPacketReader(b.Bytes()), &it, compBees); err == nil || it != (ItemStack{Bees: 1}) {
			t.Fatalf("invalid list %v changed stack", values)
		}
	}
	profile, _ := javaProfileFor(776)
	broken, _ := newItemCustomData(map[string]any{"bees": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{}}}})
	for _, it := range []ItemStack{{Bees: -1}, {Bees: 1025}, {Bees: 1, BeesRemoved: true}, {BeeData: "bad"}, {BeeData: broken, Bees: 1}} {
		it.ID, it.Count = world.ItemIDs["beehive"], 1
		var b protocol.Buffer
		if err := profile.writeSlot(&b, it); err == nil || len(b.Bytes()) != 0 {
			t.Fatalf("sent invalid stack %v", it)
		}
	}
}

func TestBeeItemPacketOrder(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	stack := func(keys string) ItemStack {
		input := `bee_nest[bees=[{entity_data:{id:"bee",` + keys + `},ticks_in_hive:1,min_ticks_in_hive:10}]]`
		it, _, ok := s.parseItemStack([]string{input}, 1)
		if !ok {
			t.Fatal(input)
		}
		return it
	}
	a, b := stack("a:1,q:2"), stack("q:2,a:1")
	if a.BeeData != b.BeeData || !a.Stackable(b) || !samePickItem(a, b) || !jukeboxSameDisc(a, b) {
		t.Fatal("ordering changed occupant identity")
	}
	c := stack("outer:{q:1,a:2},inner:{a:2,q:1}")
	for _, version := range []int32{775, 776} {
		profile, _ := javaProfileFor(version)
		encode := func(it ItemStack) []byte {
			var packet protocol.Buffer
			if err := profile.writeSlot(&packet, it); err != nil {
				t.Fatal(err)
			}
			return packet.Bytes()
		}
		if bytes.Equal(encode(a), encode(b)) {
			t.Fatalf("v%d lost key order", version)
		}
		for _, stack := range []ItemStack{a, b, c} {
			original := encode(stack)
			for _, framed := range []bool{false, true} {
				raw := original
				if framed {
					raw = untrustedSlotForTest(t, profile, stack)
				}
				r := protocol.NewPacketReader(raw)
				decoded, err := profile.readSlotInput(r, framed)
				if err != nil || !bytes.Equal(encode(decoded), original) || r.Remaining() != 0 {
					t.Fatalf("v%d framed=%v order changed %x %v", version, framed, original, err)
				}
			}
		}
	}
}
