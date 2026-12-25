package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestContainerLockRules(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	stick := ItemStack{ID: world.ItemIDs["stick"], Count: 1}
	oak := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 1}
	pair := stick
	pair.Count = 2
	key := stick
	key.Name = "Key"
	spare := key
	if !setItemCustomName(&spare, map[string]any{"text": "Key", "color": "aqua"}) {
		t.Fatal("styled key")
	}
	sword := ItemStack{ID: world.ItemIDs["wooden_sword"], Count: 1, Damage: 3}
	data := stick
	var err error
	data.CustomData, err = newItemCustomData(map[string]any{"key": int32(3), "x": int32(2)})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		rule  string
		item  ItemStack
		allow bool
	}{
		{`{}`, ItemStack{}, true},
		{`{items:"air"}`, ItemStack{}, true},
		{`{items:"air"}`, stick, false},
		{`{items:"unknown"}`, ItemStack{}, true},
		{`{items:[]}`, ItemStack{}, false},
		{`{items:[]}`, stick, false},
		{`{items:["stick","feather"],count:{min:2,max:3}}`, stick, false},
		{`{items:["stick","feather"],count:{min:2,max:3}}`, pair, true},
		{`{items:"#planks"}`, oak, true},
		{`{items:"#planks"}`, stick, false},
		{`{count:2}`, pair, true},
		{`{count:{min:1,max:1}}`, pair, false},
		{`{count:{min:3,max:1}}`, ItemStack{}, true},
		{`{items:"stick",components:{custom_name:{text:"Key"}}}`, key, true},
		{`{items:"stick",components:{custom_name:"Key"}}`, spare, false},
		{`{components:{max_stack_size:64}}`, stick, true},
		{`{components:{max_stack_size:64}}`, sword, false},
		{`{components:{damage:0}}`, stick, false},
		{`{components:{damage:3}}`, sword, true},
		{`{predicates:{damage:{damage:{min:2}}}}`, sword, true},
		{`{predicates:{damage:{durability:{min:60}}}}`, sword, false},
		{`{components:{custom_data:{key:3}}}`, data, false},
		{`{predicates:{custom_data:{key:3}}}`, data, true},
		{`{predicates:{custom_data:{key:3b}}}`, data, false},
		{`{predicates:{custom_data:{key:3}}}`, stick, false},
	} {
		v, _, bad := parseSNBTTag(q.rule, 0)
		if bad != nil {
			t.Fatalf("%s parse %v", q.rule, bad)
		}
		lock := s.decodeContainerLock(snbtToValue(v).(map[string]any))
		if got := lock.matches(s, q.item); got != q.allow {
			t.Errorf("%s normalized %v item id=%d count=%d got %v", q.rule, lock, q.item.ID, q.item.Count, got)
		}
	}
}

func TestBeaconLockData(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	p := world.Pos{X: 8, Y: 4, Z: 8}
	state, _ := world.BlockState("beacon")
	d.w.SetBlock(p, state)
	fields := map[string]any{"id": "minecraft:beacon", "x": int32(8), "y": int32(4), "z": int32(8),
		"lock": map[string]any{"items": nbt.List{Elem: nbt.TagString, Items: []any{"stick", "unknown"}}, "count": map[string]any{"min": int8(1), "max": int32(1)}, "components": map[string]any{"custom_name": map[string]any{"text": "Key"}}}}
	s.restoreBlockEntity(d, fields)
	want := map[string]any{"items": "minecraft:stick", "count": int32(1), "components": map[string]any{"minecraft:custom_name": "Key"}}
	check := func(data map[string]any) {
		t.Helper()
		if !reflect.DeepEqual(data["lock"], want) {
			t.Fatalf("lock %#v want %#v", data["lock"], want)
		}
	}
	saved, ok := s.blockEntitySaveMap(d, p)
	if !ok {
		t.Fatal("missing beacon")
	}
	check(saved)
	saved["lock"].(map[string]any)["components"].(map[string]any)["minecraft:custom_name"] = "Wrong"
	snapshot := s.chunkBlockEntities(d, 0, 0)
	if len(snapshot) != 1 {
		t.Fatalf("snapshot %v", snapshot)
	}
	check(snapshot[0])
	delete(saved, "lock")
	s.restoreBlockEntity(d, saved)
	if _, ok := d.beLocks[p]; ok {
		t.Fatal("retained removed lock")
	}
	saved["lock"] = "legacy"
	s.restoreBlockEntity(d, saved)
	if _, ok := d.beLocks[p]; ok {
		t.Fatal("string accepted as predicate")
	}
}

func TestContainerLockPackTag(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.configItemTags = map[string][]string{"test:keys": {"minecraft:stick"}, "minecraft:planks": {"minecraft:diamond"}}
	for _, q := range []struct {
		tag, item string
		allow     bool
	}{
		{"#test:keys", "stick", true},
		{"#test:keys", "diamond", false},
		{"#planks", "diamond", true},
		{"#planks", "oak_planks", false},
		{"#test:unknown", "stick", true},
	} {
		lock := s.decodeContainerLock(map[string]any{"items": q.tag})
		if lock.matches(s, ItemStack{ID: world.ItemIDs[q.item], Count: 1}) != q.allow {
			t.Errorf("tag %s item %s", q.tag, q.item)
		}
	}
}
