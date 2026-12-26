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
