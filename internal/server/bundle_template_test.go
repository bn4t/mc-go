package server

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

func TestBundleTemplateRoundTrip(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, input := range []string{
		`bundle[bundle_contents=[{id:"stone",components:{"!max_stack_size":{}}}]]`,
		`bundle[bundle_contents=[{id:"bee_nest",components:{"minecraft:bees":[{entity_data:{id:"bee",q:1,a:9},ticks_in_hive:12,min_ticks_in_hive:15}]}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{"!bundle_contents":{}}}]]`,
		`bundle[bundle_contents=[{id:"bundle",components:{bundle_contents:[{id:"stone",count:65}]}}]]`,
		`bundle[bundle_contents=[{id:"barrel",components:{container:[{slot:255,item:"gold_ingot"}]}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{custom_data:{q:1,a:2},custom_name:"Pack",block_state:{q:"one",a:"two"}}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{"minecraft:custom_name":"Pack","minecraft:custom_data":{q:1,a:2},"minecraft:block_state":{q:"one",a:"two"}}}]]`,
		`bundle[bundle_contents=["gold_ingot",{id:"stone"},"dirt",{id:"granite",count:4}]]`,
		`bundle[bundle_contents=[{id:"light",components:{"minecraft:block_state":{level:"15"}}}]]`,
		`bundle[bundle_contents=[{id:"beehive",components:{"minecraft:block_state":{}}}]]`,
		`bundle[bundle_contents=[{id:"stone",components:{"!minecraft:block_state":{}}}]]`,
		`bundle[bundle_contents=["stone",{id:"gold_nugget",count:3}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1}]]`,
		`bundle[bundle_contents=[{id:"stone",count:true}]]`,
		`bundle[bundle_contents=[{id:"stone",count:2.5}]]`,
		`bundle[bundle_contents=[{id:"bee_nest",count:1,components:{"!minecraft:block_state":{}}}]]`,
		`bundle[bundle_contents=[{id:"bee_nest",count:1,components:{"minecraft:bees":[]}}]]`,
		`bundle[bundle_contents=[{id:"beehive",count:1,components:{"!minecraft:bees":{}}}]]`,
		`bundle[bundle_contents=[{id:"decorated_pot",count:1,components:{"minecraft:pot_decorations":["brick"]}}]]`,
		`bundle[bundle_contents=[{id:"barrel",count:1,components:{"minecraft:container":[]}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1,components:{"minecraft:block_state":{q:"one",a:"two"}}}]]`,
		`bundle[bundle_contents=[{id:"bundle",count:1,components:{"minecraft:bundle_contents":[{id:"bee_nest",components:{"minecraft:block_state":{honey_level:"0"}}}]}}]]`,
		`bundle[bundle_contents=[{id:"chest",count:1,components:{"minecraft:container":[{slot:7,item:"stone"}]}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:70,components:{"minecraft:max_stack_size":85}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1,components:{"minecraft:custom_name":"Tag","minecraft:custom_data":{a:1}}}]]`,
		`bundle[bundle_contents=[{id:"bee_nest",count:1,components:{"minecraft:custom_name":"Tag","minecraft:block_state":{honey_level:"3"},"minecraft:bees":[]}}]]`,
		`bundle[bundle_contents=[{id:"stone",count:1,components:{"minecraft:bundle_contents":[]}}]]`,
		`bundle[bundle_contents=[{id:"honeycomb",count:64},{id:"stone",count:2}]]`,
		`bundle[bundle_contents=[{id:"white_bundle",count:1,components:{"minecraft:bundle_contents":["stone","sand"]}}]]`,
		`bundle[bundle_contents=[]]`,
		`bundle[!bundle_contents]`,
		`stone[!bundle_contents]`,
		`stone[bundle_contents=[]]`,
		`chest[container=[{slot:1,item:{id:"bundle",components:{"minecraft:bundle_contents":[]}}}]]`,
	} {
		it, _, ok := s.parseItemStack([]string{input}, 1)
		if !ok {
			t.Errorf("item rejected %s", input)
			continue
		}
		before := itemNBT(it)
		restored := itemFromNBT(before)
		if !samePickItem(restored, it) || !reflect.DeepEqual(itemNBT(restored), before) {
			t.Errorf("%s changed on reload %v to %v", input, before, itemNBT(restored))
		}
		for _, version := range []int32{775, 776} {
			profile, _ := javaProfileFor(version)
			var original protocol.Buffer
			if err := profile.writeSlot(&original, it); err != nil {
				t.Fatalf("%s v%d encode %v", input, version, err)
			}
			for _, framed := range []bool{false, true} {
				raw := original.Bytes()
				if framed {
					raw = untrustedSlotForTest(t, profile, it)
				}
				r := protocol.NewPacketReader(raw)
				got, err := profile.readSlotInput(r, framed)
				if err != nil || r.Remaining() != 0 || !samePickItem(got, it) {
					t.Errorf("%s v%d framed %v decoded %v err %v", input, version, framed, itemNBT(got), err)
					continue
				}
				var again protocol.Buffer
				if err := profile.writeSlot(&again, got); err != nil || !bytes.Equal(original.Bytes(), again.Bytes()) {
					t.Errorf("%s v%d framed %v wire %x became %x %v", input, version, framed, original.Bytes(), again.Bytes(), err)
				}
			}
		}
	}
}

func TestNestedBundleSnapshot(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	parse := func(input string) ItemStack {
		it, _, ok := s.parseItemStack([]string{input}, 1)
		if !ok {
			t.Fatalf("rejected %s", input)
		}
		return it
	}
	leaf := parse(`stone[custom_data={q:8,a:1}]`)
	empty := parse("bundle")
	child := leaf
	for depth := 1; depth <= maxItemTemplateDepth; depth++ {
		outer := empty
		outer.setBundleTemplates([]ItemStack{child})
		if size := len(outer.Bundle); size > 256*depth {
			t.Fatalf("snapshot at depth %d uses %d bytes", depth, size)
		}
		if depth == 2 {
			legacy := empty
			raw, err := json.Marshal([]ItemStack{child})
			if err != nil {
				t.Fatal(err)
			}
			legacy.Bundle = string(raw)
			if legacy.Bundle == outer.Bundle || !samePickItem(bundleRemove(&legacy), child) {
				t.Fatal("older quoted snapshot failed to load")
			}
		}
		child = outer
	}
	for _, version := range []int32{775, 776} {
		p, _ := javaProfileFor(version)
		var b protocol.Buffer
		if err := p.writeSlot(&b, child); err != nil {
			t.Fatalf("v%d outbound depth %d: %v", version, maxItemTemplateDepth, err)
		}
		if _, err := p.readSlot(protocol.NewPacketReader(b.Bytes())); err == nil {
			t.Fatalf("v%d incoming depth limit lost", version)
		}
		tooDeep := empty
		tooDeep.setBundleTemplates([]ItemStack{child})
		var invalid protocol.Buffer
		if err := p.writeSlot(&invalid, tooDeep); err == nil {
			t.Fatalf("v%d accepted excessive depth", version)
		}
	}
	back := itemFromNBT(itemNBT(child))
	if !samePickItem(child, back) {
		t.Fatal("nested snapshot changed on native reload")
	}
	for range maxItemTemplateDepth {
		child = bundleRemove(&child)
		back = bundleRemove(&back)
	}
	if !samePickItem(child, leaf) || !samePickItem(back, leaf) || child.customWire != leaf.customWire {
		t.Fatal("lost nested data")
	}
}

func TestBundleTemplateExtraction(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	parse := func(input string) ItemStack {
		it, _, ok := s.parseItemStack([]string{input}, 1)
		if !ok {
			t.Fatal(input)
		}
		return it
	}
	it := parse(`bundle[bundle_contents=[{id:"bee_nest",components:{bees:[],block_state:{honey_level:"0"}}},{id:"bundle",components:{bundle_contents:[]}},{id:"sand",count:3}]]`)
	list := bundleContentsNBT(it)
	if len(list.Items) != 3 {
		t.Fatal(list)
	}
	for i, entry := range list.Items {
		m := entry.(map[string]any)
		if _, ok := m["count"]; ok != (i == 2) {
			t.Fatalf("entry %d count %v", i, m)
		}
		if i < 2 && len(m["components"].(map[string]any)) != 2-i {
			t.Fatalf("lost template %v", m)
		}
	}
	for _, want := range []string{"bee_nest", "bundle", "sand"} {
		got := bundleRemove(&it)
		if !samePickItem(got, parse(want)) {
			t.Fatalf("extract %s got %v", want, itemNBT(got))
		}
	}
	if it.Bundle != "" || it.bundleWire != "" || it.BundleRemoved {
		t.Fatal("empty bundle patch survived")
	}
	removed := parse("bundle[!bundle_contents]")
	if samePickItem(removed, it) || removed.Stackable(it) || !removed.BundleRemoved || jukeboxSameDisc(removed, it) {
		t.Fatal("removed default collapsed")
	}
	a := parse(`stone[bundle_contents=[{id:"stone",components:{block_state:{a:"2",q:"1"}}}]]`)
	b := parse(`stone[bundle_contents=[{id:"stone",components:{block_state:{q:"1",a:"2"}}}]]`)
	if !a.Stackable(b) || !samePickItem(a, b) || !jukeboxSameDisc(a, b) || a.bundleWire == b.bundleWire {
		t.Fatal("template order changed identity or was lost")
	}
	if child := bundleRemove(&b); child.stateWire == "" {
		t.Fatal("lost nested order on extraction")
	}
	if !reflect.DeepEqual(bundleContentsNBT(parse("stone[bundle_contents=[]]")), nbt.List{}) {
		t.Fatal("empty list type")
	}
}

func TestCustomDataPacketIdentity(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tmpl := range []string{
		"stone[custom_data=$]",
		"paper[custom_data='$']",
		"stone[custom_data={q:[I;3,5],a:[$,{a:4,q:6}]}]",
		"stone[bundle_contents=[{id:'stick',components:{custom_data:$}}]]",
		"stone[bundle_contents=[{id:'bundle',components:{bundle_contents:[{id:'stick',components:{custom_data:$}}]}}]]",
		"barrel[container=[{slot:30,item:{id:'stick',components:{custom_data:$}}}]]",
	} {
		parse := func(data string) ItemStack {
			it, _, ok := s.parseItemStack([]string{strings.ReplaceAll(tmpl, "$", data)}, 1)
			if !ok {
				t.Fatalf("%s %s", tmpl, data)
			}
			return it
		}
		a, b := parse("{a:3,q:4}"), parse("{q:4,a:3}")
		if !a.Stackable(b) || !samePickItem(a, b) || !reflect.DeepEqual(itemNBT(a), itemNBT(b)) {
			t.Fatalf("key order changed identity %s", tmpl)
		}
		for _, version := range []int32{775, 776} {
			profile, _ := javaProfileFor(version)
			bytesOf := func(it ItemStack) []byte {
				var buf protocol.Buffer
				if err := profile.writeSlot(&buf, it); err != nil {
					t.Fatal(err)
				}
				return buf.Bytes()
			}
			if bytes.Equal(bytesOf(a), bytesOf(b)) {
				t.Fatalf("v%d ordered packet lost %s", version, tmpl)
			}
			for _, it := range []ItemStack{a, b} {
				for _, framed := range []bool{false, true} {
					raw := bytesOf(it)
					if framed {
						raw = untrustedSlotForTest(t, profile, it)
					}
					r := protocol.NewPacketReader(raw)
					got, err := profile.readSlotInput(r, framed)
					if err != nil || r.Remaining() != 0 || !bytes.Equal(bytesOf(it), bytesOf(got)) {
						t.Fatalf("v%d framed %v %s: %x decoded %x (%v)", version, framed, tmpl, bytesOf(it), bytesOf(got), err)
					}
				}
			}
		}
	}
}
