package server

import (
	"bytes"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestHivePropertyLoad(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	s.runSetblock("", []string{"8", "-60", "8", `bee_nest[honey_level=4]{flower_pos:[1.8d,-2.3d,8.0d,7.0d],bees:[{}, {entity_data:{id:"bee",Age:-13,profile:{a:1,q:2}},ticks_in_hive:3,min_ticks_in_hive:4},{entity_data:{id:"missing"},ticks_in_hive:6,min_ticks_in_hive:0},{entity_data:{id:"cow"},ticks_in_hive:-2,min_ticks_in_hive:4}],components:{"minecraft:custom_name":"Home","minecraft:bees":[]}}`, "strict"})
	state := d.w.GetBlock(pos)
	before, ok := s.blockEntitySaveMap(d, pos)
	if !ok || d.bees[pos] != 2 || !reflect.DeepEqual(before["flower_pos"], []int32{1, -2, 8}) {
		t.Fatalf("fields %v", before)
	}
	for range 2 {
		it := pickedBlockStack(state, true)
		pickHive(d.genericBE[pos], d.bees[pos], &it)
		if it.Bees != 2 || it.BlockState != "honey_level=4" || it.Name != "Home" || it.BlockEntityData.Type != hiveBlockID {
			t.Fatalf("item %v", itemNBT(it))
		}
		if !reflect.DeepEqual(it.beeRecords(), before["bees"]) {
			t.Fatalf("records %v", it.beeRecords())
		}
		if !reflect.DeepEqual(it.BlockEntityData.compound(), map[string]any{"flower_pos": []int32{1, -2, 8}}) {
			t.Fatal("flower")
		}
		it.beeRecords().Items[0].(map[string]any)["entity_data"].(map[string]any)["Age"] = int32(40)
		if got, _ := s.blockEntitySaveMap(d, pos); !reflect.DeepEqual(got, before) {
			t.Fatal("pick mutated source")
		}
		delete(d.genericBE, pos)
		delete(d.bees, pos)
		s.restoreBlockEntity(d, before)
	}
	s.runSetblock("", []string{"8", "-60", "8", "stone", "strict"})
	if d.genericBE[pos] != nil || d.bees[pos] != 0 {
		t.Fatal("hive still present")
	}
}

func TestHivePropertyPlacement(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	s.runSetblock("", []string{"8", "-60", "8", "beehive[honey_level=3]", "strict"})
	state := d.w.GetBlock(pos)
	input := `beehive[block_state={honey_level:"3"},block_entity_data={id:"beehive",flower_pos:[I;2,3,5],bees:[{entity_data:{id:"cow"},ticks_in_hive:2,min_ticks_in_hive:1}]},custom_name="Home",bees=[{entity_data:{id:"bee",data:{q:1,a:2}},ticks_in_hive:8,min_ticks_in_hive:40}]]`
	held, _, ok := s.parseItemStack([]string{input}, 1)
	if !ok || !s.applyPlacedStorage(d, pos, state, held) {
		t.Fatal("placement")
	}
	g := d.genericBE[pos]
	if g == nil || d.bees[pos] != 1 || !reflect.DeepEqual(g.fields["bees"], held.beeRecords()) {
		t.Fatal("item list did not replace block data")
	}
	if !reflect.DeepEqual(g.fields["components"], map[string]any{"minecraft:custom_name": "Home"}) {
		t.Fatalf("retained %v", g.fields)
	}
	if len(g.hiveKeys) == 0 {
		t.Fatal("lost property order")
	}
	for _, ticks := range []int32{8, 9} {
		g.fields["bees"].(nbt.List).Items[0].(map[string]any)["ticks_in_hive"] = ticks
		got := pickedBlockStack(state, true)
		pickHive(g, 1, &got)
		want := held.beeRecords()
		want.Items[0].(map[string]any)["ticks_in_hive"] = ticks
		if !reflect.DeepEqual(want, got.beeRecords()) {
			t.Fatal("stale packet timers")
		}
		var b protocol.Buffer
		got.writeBeeRecords(&b)
		expect := append([]byte(nil), held.beeWire...)
		if len(expect) < 2 {
			t.Fatal("missing wire data")
		}
		expect[len(expect)-2] = byte(ticks)
		if !bytes.Equal(b.Bytes(), expect) {
			t.Fatalf("record order or timer mismatch %x versus %x", b.Bytes(), expect)
		}
	}
	if !s.applyPlacedStorage(d, pos, state, ItemStack{ID: held.ID, Count: 1}) || d.bees[pos] != 0 || len(d.genericBE[pos].fields) != 1 {
		t.Fatal("stale occupant data")
	}
}

func TestHivePositions(t *testing.T) {
	for _, v := range []any{[]int32{1, -2, 3, 4}, []byte{1, 254, 3}, []int64{1, 4294967294, 3}, nbt.List{Items: []any{int32(1), int16(-2), float32(3.5)}}} {
		if !reflect.DeepEqual(hiveFlowerPos(v), []int32{1, -2, 3}) {
			t.Fatal(v)
		}
	}
	for _, v := range []any{[]byte{1, 2}, []int32{1}, []int64{}, nbt.List{}, nbt.List{Items: []any{int32(1), "2", int32(3)}}, "1 2 3"} {
		if hiveFlowerPos(v) != nil {
			t.Fatal(v)
		}
	}
	fields := map[string]any{"bees": nbt.List{Elem: nbt.TagCompound, Items: []any{defaultBeeRecord()}}}
	if got := hiveRecords(fields, 3); len(got.Items) != 3 || len(fields["bees"].(nbt.List).Items) != 1 {
		t.Fatal("padding mutated source")
	}
	if got := hiveRecords(fields, 0); got.Elem != nbt.TagEnd || len(got.Items) != 0 {
		t.Fatal("empty hive")
	}
}
