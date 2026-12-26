package server

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestBlockStateItemTemplates(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, name := range []string{"bee_nest", "beehive", "light", "test_block", "waxed_oxidized_copper_golem_statue", "stone"} {
		for _, inner := range []bool{false, true} {
			for _, value := range []string{"", "{}", `{honey_level:"0"}`, `{level:"15"}`, `{mode:"start"}`, `{copper_golem_pose:"standing"}`, `{honey_level:"5",facing:"south"}`, `{"a=b":"q,x=y","x,y":"a=b"}`, `{q:"first",a:"second"}`} {
				key, tag := "minecraft:block_state", value
				input := name + "[block_state=" + value + "]"
				if value == "" {
					key, tag = "!minecraft:block_state", "{}"
					input = name + "[!block_state]"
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
				key, want := blockStatePrototype(name)
				present := value != "" && (inner || value != "{"+key+":\""+want+"\"}")
				if it.BlockStateRemoved != removed || (it.BlockState != "") != present {
					t.Fatalf("%s present=%v removed=%v", input, (it.BlockState != ""), it.BlockStateRemoved)
				}
				if !inner && itemComponentPresent(it.ID, blockStateComponent, itemComponentsNBT(it)) != (value != "") {
					t.Fatalf("component presence %s", input)
				}
				raw, err := json.Marshal(stack)
				if err != nil {
					t.Fatal(err)
				}
				var saved ItemStack
				if err := json.Unmarshal(raw, &saved); err != nil || !samePickItem(saved, stack) {
					t.Fatalf("json %s %v", input, err)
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

func TestBlockStateItemIdentity(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	stack := func(input string) ItemStack {
		st, _, ok := s.parseItemStack([]string{input}, 1)
		if !ok {
			t.Fatal(input)
		}
		return st
	}
	a := stack(`stone[block_state={q:"1",a:"2"}]`)
	b := stack(`stone[block_state={a:"2",q:"1"}]`)
	c := stack(`stone[block_state={q:"0",a:"2",q:"1"}]`)
	if !a.Stackable(b) || !samePickItem(a, b) || !equipMatch(a, b) || !jukeboxSameDisc(a, b) {
		t.Fatal("property order changed equality")
	}
	for _, it := range []ItemStack{stack(`stone[block_state={q:"1,a=2"}]`), stack("stone"), stack("stone[block_state={}]")} {
		if it.Stackable(a) || samePickItem(it, a) || equipMatch(it, a) {
			t.Fatal("lost a property boundary")
		}
	}
	for _, version := range []int32{775, 776} {
		profile, _ := javaProfileFor(version)
		encode := func(it ItemStack) []byte {
			var p protocol.Buffer
			if err := profile.writeSlot(&p, it); err != nil {
				t.Fatal(err)
			}
			return p.Bytes()
		}
		if bytes.Equal(encode(a), encode(b)) || !bytes.Equal(encode(a), encode(c)) {
			t.Fatalf("v%d property order", version)
		}
		for _, it := range []ItemStack{a, b, c} {
			r := protocol.NewPacketReader(untrustedSlotForTest(t, profile, it))
			got, err := profile.readSlotInput(r, true)
			if err != nil || r.Remaining() != 0 || !bytes.Equal(encode(got), encode(it)) {
				t.Fatalf("v%d property wire order %v", version, err)
			}
		}
	}
	base := stack("beehive")
	if !base.Stackable(stack(`beehive[block_state={honey_level:"0"}]`)) || base.Stackable(stack("beehive[!block_state]")) || base.Stackable(stack("beehive[block_state={}]")) {
		t.Fatal("default map identity")
	}
	block := world.BlockItemStates[base.ID]
	for _, value := range []string{`{a:"b,honey_level=4"}`, `{"a=b,honey_level":"4"}`, `{honey_level:"1,other=2"}`} {
		it := stack("beehive[block_state=" + value + "]")
		if blockStateComponentApply(block, it) != block {
			t.Fatalf("literal property changed state %s", value)
		}
		if _, ok := placedBlockComponents(it)[blockStateComponent]; ok {
			t.Fatal("properties left on block entity")
		}
	}
	changed := blockStateComponentApply(block, stack(`beehive[block_state={honey_level:"4",other:"v"}]`))
	if honey, ok := world.StateProperty(changed, "honey_level"); !ok || honey != "4" {
		t.Fatal("missing honey")
	}
	for _, state := range []world.Block{block, changed} {
		drop := lootCopyState(map[string]any{"properties": []any{"honey_level"}}, base, &lootCtx{block: "beehive", state: state})
		if !reflect.DeepEqual(drop, pickedBlockStack(state, true)) {
			t.Fatalf("loot and pick disagree on %d", state)
		}
	}
}

func TestBlockStateItemBounds(t *testing.T) {
	for _, payload := range [][]byte{{255, 255, 255, 255, 15}, {129, 1}, {1}, {1, 0}, {1, 1, 'a', 2, 'b'}} {
		var it ItemStack
		if err := it.readBlockState(protocol.NewPacketReader(payload)); err == nil {
			t.Fatalf("accepted %x", payload)
		}
	}
	for _, name := range world.ItemNames {
		id := world.ItemIDs[name]
		key, _ := blockStatePrototype(name)
		if (key != "") != defaultItemComponent(id, blockStateComponent) {
			t.Fatalf("prototype %s", name)
		}
	}
}
