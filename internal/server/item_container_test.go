package server

import (
	"mc-go/internal/world"
	"testing"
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
