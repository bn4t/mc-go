package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestContainerItemTemplateLimits(t *testing.T) {
	s := New("unused")
	for _, input := range []string{
		`barrel[container=[{slot:256,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:1000,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:-1,item:{id:"minecraft:stick",count:2}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:paper",count:0}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:diamond_sword",count:7}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:stick",count:99}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:torch",count:128}}]]`,
		`barrel[container=[{slot:2,item:{id:"minecraft:air",count:1}}]]`,
	} {
		if item, _, ok := s.parseItemStack([]string{input}, 1); ok || !item.Empty() {
			t.Fatalf("accepted %s", input)
		}
	}
	input := `barrel[container=[{slot:0,item:{id:"minecraft:paper",count:3,components:{"minecraft:custom_name":"Mark"}}},{slot:2,item:"minecraft:stone"}]]`
	item, _, ok := s.parseItemStack([]string{input}, 1)
	if !ok || item.Contents == nil {
		t.Fatal("missing contents")
	}
	first, last := item.Contents[0], item.Contents[2]
	if first.ID != world.ItemIDs["paper"] || first.Count != 3 || first.Name != "Mark" || !item.Contents[1].Empty() || last.ID != world.ItemIDs["stone"] || last.Count != 1 {
		t.Fatalf("decoded %v", itemNBT(item))
	}
	if !samePickItem(item, itemFromNBT(itemNBT(item))) {
		t.Fatal("changed after native item save")
	}
}

func TestItemContainerSlotRange(t *testing.T) {
	var blank ItemStack
	for _, idx := range []int{-1, 0, 27, 255, 256} {
		if !blank.containedAt(idx).Empty() {
			t.Fatalf("slot %d on empty container", idx)
		}
	}
	s := New("unused")
	entry := `barrel[container=[{slot:1,item:"minecraft:stone"},{slot:27,item:{id:"minecraft:diamond",count:2}},{slot:255,item:{id:"minecraft:paper",count:3,components:{"minecraft:custom_name":"Last"}}}]]`
	it, _, ok := s.parseItemStack([]string{entry}, 1)
	if !ok || it.ExtraContents == nil || len(*it.ExtraContents) != 2 || it.containedLength() != 256 || it.containedAt(255).Name != "Last" || !it.containedAt(230).Empty() {
		t.Fatal("sparse item setup")
	}
	for _, version := range []int32{775, 776} {
		profile, _ := javaProfileFor(version)
		var trusted protocol.Buffer
		if err := profile.writeSlot(&trusted, it); err != nil {
			t.Fatal(err)
		}
		for _, untrusted := range []bool{false, true} {
			raw := trusted.Bytes()
			if untrusted {
				raw = untrustedSlotForTest(t, profile, it)
			}
			r := protocol.NewPacketReader(raw)
			got, err := profile.readSlotInput(r, untrusted)
			if err != nil || r.Remaining() != 0 || !samePickItem(got, it) {
				t.Fatalf("protocol %d framed %v got %v, %v", version, untrusted, itemNBT(got), err)
			}
		}
	}
	var b protocol.Buffer
	b.VarInt(1)
	b.VarInt(it.ID)
	b.VarInt(1)
	b.VarInt(0)
	b.VarInt(compContainer)
	b.VarInt(257)
	b.Raw(make([]byte, 257))
	if _, err := readCanonicalSlot(protocol.NewPacketReader(b.Bytes()), 0); err == nil {
		t.Fatal("accepted 257 positions")
	}
	native := itemFromNBT(itemNBT(it))
	if !samePickItem(it, native) {
		t.Fatalf("changed during save %v", itemNBT(native))
	}
	native.putContained(255, ItemStack{ID: world.ItemIDs["paper"], Count: 2, Name: "Last"})
	if samePickItem(it, native) {
		t.Fatal("ignored a changed final slot")
	}
}

func TestExtraItemSlotsInSaveGraph(t *testing.T) {
	inner := ItemStack{ID: world.ItemIDs["barrel"], Count: 1}
	inner.putContained(254, ItemStack{ID: world.ItemIDs["paper"], Count: 9})
	outer := ItemStack{ID: world.ItemIDs["barrel"], Count: 1}
	outer.putContained(37, inner)
	outer.putContained(244, inner)
	var clone dataSaveCloner
	saved := clone.item(outer)
	clone.finish()
	left, right := saved.containedAt(37), saved.containedAt(244)
	if left.ExtraContents == inner.ExtraContents || left.ExtraContents != right.ExtraContents || !samePickItem(saved, outer) {
		t.Fatal("save graph aliasing")
	}
	inner.putContained(254, ItemStack{ID: world.ItemIDs["emerald"], Count: 3})
	if left.containedAt(254).ID != world.ItemIDs["paper"] || samePickItem(saved, outer) {
		t.Fatal("source edit reached detached items")
	}
	cycle := ItemStack{ID: world.ItemIDs["barrel"], Count: 1}
	cycle.putContained(42, inner)
	cycle.putContained(255, cycle)
	var b protocol.Buffer
	profile, _ := javaProfileFor(ProtocolVersion)
	if err := profile.writeSlot(&b, cycle); err == nil {
		t.Fatal("cyclic extended inventory accepted")
	}
}

func TestItemContainerDefaults(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		name     string
		implicit bool
	}{
		{"barrel", true}, {"trapped_chest", true}, {"blue_shulker_box", true}, {"campfire", true}, {"oak_shelf", true}, {"decorated_pot", true},
		{"copper_chest", false}, {"stone", false}, {"paper", false}, {"chest_minecart", false}, {"music_disc_cat", false},
	} {
		plain := ItemStack{ID: world.ItemIDs[tc.name], Count: 1}
		for _, remove := range []bool{false, true} {
			suffix := "[container=[]]"
			if remove {
				suffix = "[!container]"
			}
			input := tc.name + suffix
			got, _, ok := s.parseItemStack([]string{input}, 1)
			if !ok {
				t.Fatalf("rejected %s", input)
			}
			unchanged := remove != tc.implicit
			if (got == plain) != unchanged || samePickItem(got, plain) != unchanged || got.Stackable(plain) != unchanged || jukeboxSameDisc(got, plain) != unchanged {
				t.Errorf("%s matched the prototype incorrectly", input)
			}
			if got.ContainerRemoved != (tc.implicit && remove) || (got.Contents != nil) != (!tc.implicit && !remove) {
				t.Fatalf("%s wrong container patch", input)
			}
			saved := itemComponentsNBT(got)
			if itemComponentPresent(got.ID, containerComponent, saved) == remove {
				t.Errorf("%s wrong effective contents %v", input, saved)
			}
			if !samePickItem(got, itemFromNBT(itemNBT(got))) {
				t.Errorf("%s native item changed: %v", input, itemNBT(got))
			}
			for _, version := range []int32{775, 776} {
				profile, _ := javaProfileFor(version)
				var b protocol.Buffer
				if err := profile.writeSlot(&b, got); err != nil {
					t.Fatalf("%s %d: %v", input, version, err)
				}
				for _, untrusted := range []bool{false, true} {
					raw := b.Bytes()
					if untrusted {
						raw = untrustedSlotForTest(t, profile, got)
					}
					r := protocol.NewPacketReader(raw)
					copy, err := profile.readSlotInput(r, untrusted)
					if err != nil || r.Remaining() != 0 || !samePickItem(copy, got) {
						t.Errorf("%s version %d framed %v: got %v from %x (%v)", input, version, untrusted, itemNBT(copy), raw, err)
					}
				}
			}
		}
	}
}

func TestItemContainerWireWidth(t *testing.T) {
	for _, version := range []int32{775, 776} {
		profile, _ := javaProfileFor(version)
		for _, width := range []uint16{1, 3, 27, 28, 128, 256} {
			for _, filled := range []bool{false, true} {
				if filled && width < 3 {
					continue
				}
				it := ItemStack{ID: world.ItemIDs["barrel"], Count: 1, Contents: new([shulkerSlots]ItemStack), ContainerWidth: width}
				if filled {
					it.putContained(1, ItemStack{ID: world.ItemIDs["paper"], Count: 2})
				}
				var b protocol.Buffer
				if err := profile.writeSlot(&b, it); err != nil {
					t.Fatal(err)
				}
				for _, untrusted := range []bool{false, true} {
					raw := b.Bytes()
					if untrusted {
						raw = untrustedSlotForTest(t, profile, it)
					}
					r := protocol.NewPacketReader(raw)
					got, err := profile.readSlotInput(r, untrusted)
					if err != nil || r.Remaining() != 0 || !samePickItem(got, it) || got.containedLength() != int(width) {
						t.Fatalf("protocol %d length %d framed %v got %d, %v", version, width, untrusted, got.containedLength(), err)
					}
				}
				saved := itemComponentsNBT(it)
				if _, ok := saved[containerComponent]; !ok {
					t.Fatal("lost explicit container")
				}
				native := itemFromNBT(itemNBT(it))
				want := 0
				if filled {
					want = 2
				}
				if native.containedLength() != want || samePickItem(native, it) {
					t.Fatalf("native length %d got %d", width, native.containedLength())
				}
			}
		}
		for _, bad := range []ItemStack{
			{ID: 1, Count: 1, ContainerWidth: 3},
			{ID: 1, Count: 1, Contents: new([shulkerSlots]ItemStack), ContainerWidth: 257},
			{ID: 1, Count: 1, Contents: new([shulkerSlots]ItemStack), ContainerRemoved: true},
		} {
			var b protocol.Buffer
			if err := profile.writeSlot(&b, bad); err == nil {
				t.Fatalf("protocol %d accepted invalid container", version)
			}
		}
	}
}

func TestNestedContainerPatches(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, name := range []string{"barrel", "stone", "copper_chest", "shulker_box"} {
		for _, remove := range []bool{false, true} {
			key, val := "minecraft:container", "[]"
			if remove {
				key, val = "!minecraft:container", "{}"
			}
			input := "chest[container=[{slot:32,item:{id:\"" + name + "\",components:{\"" + key + "\":" + val + "}}}]]"
			it, _, ok := s.parseItemStack([]string{input}, 1)
			if !ok {
				t.Fatalf("rejected %s", input)
			}
			child := it.containedAt(32)
			if child.ContainerRemoved != remove || (child.Contents == nil) != remove {
				t.Fatalf("lost patch %s", input)
			}
			if native := itemFromNBT(itemNBT(it)); !samePickItem(it, native) {
				t.Fatalf("native roundtrip %s: %v", input, itemNBT(native))
			}
			for _, version := range []int32{775, 776} {
				profile, _ := javaProfileFor(version)
				var b protocol.Buffer
				if err := profile.writeSlot(&b, it); err != nil {
					t.Fatal(err)
				}
				for _, untrusted := range []bool{false, true} {
					raw := b.Bytes()
					if untrusted {
						raw = untrustedSlotForTest(t, profile, it)
					}
					r := protocol.NewPacketReader(raw)
					got, err := profile.readSlotInput(r, untrusted)
					if err != nil || r.Remaining() != 0 || !samePickItem(it, got) {
						t.Fatalf("%s version %d framed %v got %v %v", input, version, untrusted, itemNBT(got), err)
					}
				}
			}
		}
	}
}

func TestContainerStackIdentity(t *testing.T) {
	makeItem := func(index int, count int32) ItemStack {
		out := ItemStack{ID: world.ItemIDs["barrel"], Count: 1}
		box := ItemStack{ID: world.ItemIDs["shulker_box"], Count: 1}
		box.putContained(index, ItemStack{ID: world.ItemIDs["paper"], Count: count, RepairCost: 2, Name: "Note"})
		out.putContained(32, box)
		return out
	}
	left, right := makeItem(255, 3), makeItem(255, 3)
	right.Count = 7
	child := right.containedAt(32)
	paper := child.containedAt(255)
	paper.patchOrder = string([]byte{compRepairCost, compCustomName})
	child.putContained(255, paper)
	if !left.Stackable(right) || !right.Stackable(left) {
		t.Fatal("independent matching containers should stack")
	}
	for _, other := range []ItemStack{makeItem(254, 3), makeItem(255, 2), makeItem(1, 3), {ID: left.ID, Count: 1}, {ID: left.ID, Count: 1, ContainerRemoved: true}} {
		if left.Stackable(other) || other.Stackable(left) {
			t.Fatal("merged distinct containers")
		}
	}
	wide := makeItem(1, 3)
	wider := makeItem(1, 3)
	wider.ContainerWidth = 34
	if wide.Stackable(wider) {
		t.Fatal("merged different list lengths")
	}
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "BoxGrant", 0, 70, 0)
	p.setMode(GameModeSurvival)
	p.inv[36] = left
	p.inv[45] = right
	s.runGive("BoxGrant", []string{"@s", `barrel[container=[{slot:32,item:{id:"shulker_box",components:{"minecraft:container":[{slot:255,item:{id:"paper",count:3,components:{"minecraft:custom_name":"Note","minecraft:repair_cost":2}}}]}}}]]`, "64"})
	if p.inv[36].Count != 64 || p.inv[45].Count != 8 || !p.inv[37].Empty() || !p.inv[36].Stackable(left) || !p.inv[45].Stackable(right) {
		t.Fatalf("selected and offhand counts %d %d, second slot %d", p.inv[36].Count, p.inv[45].Count, p.inv[37].Count)
	}
}
