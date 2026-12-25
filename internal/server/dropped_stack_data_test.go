package server

import (
	"bytes"
	"testing"

	"mc-go/internal/world"
)

func TestSavedEntityStack(t *testing.T) {
	for _, tc := range []struct {
		count any
		want  int32
	}{
		{int16(-1), 1}, {int8(0), 1}, {int32(99), 99}, {int64(100), 1}, {"4", 1}, {float32(98.5), 98}, {nil, 1},
	} {
		st := savedEntityStack(map[string]any{"id": "minecraft:stone", "count": tc.count})
		if st.ID != world.ItemIDs["stone"] || st.Count != tc.want {
			t.Fatalf("%#v got item %d count %d, want stone x%d", tc.count, st.ID, st.Count, tc.want)
		}
	}
	for _, v := range []any{nil, int8(1), map[string]any{}, map[string]any{"id": "minecraft:air"}, map[string]any{"id": "minecraft:not_there"}} {
		if !savedEntityStack(v).Empty() {
			t.Fatalf("invalid item accepted: %#v", v)
		}
	}
}

func TestDroppedStackLoad(t *testing.T) {
	s := nativeSaveTestServer(t)
	e := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("item"), Item: ItemStack{ID: world.ItemIDs["stone"], Count: 4}})
	target := &dataEntity{mob: e}
	save := target.saveMap(s.gameTime(), s.entities)
	save.m["Item"] = map[string]any{"id": "minecraft:iron_sword", "count": int32(1), "components": map[string]any{"minecraft:damage": int32(3)}}
	save.m["Age"] = int16(81)
	save.m["PickupDelay"] = int16(5)
	s.applyDataEntity(target, save)
	if e.Item.ID != world.ItemIDs["iron_sword"] || e.Item.Damage != 3 || e.ItemAge != 81 || e.PickupDelay != 5 || e.dataSyncTick != s.gameTime() || !bytes.Equal(e.dataSync, []byte{8, 7, 1, 0xbf, 7, 1, 0, 3, 3, 0xff}) {
		t.Fatalf("sword %d damage %d age %d delay %d metadata %x", e.Item.ID, e.Item.Damage, e.ItemAge, e.PickupDelay, e.dataSync)
	}
	for _, key := range []string{"Item", "Age", "PickupDelay", "Owner", "Thrower"} {
		if _, ok := e.ExtraNBT[key]; ok {
			t.Fatalf("raw %s masks live state", key)
		}
	}
	s.mobSyncFlush(e)
	if e.dataSync != nil {
		t.Fatal("stack not sent while frozen")
	}
	s.itemTickStep()
	updated := target.saveMap(s.gameTime(), s.entities)
	if updated.m["Age"] != int16(82) || updated.m["PickupDelay"] != int16(4) {
		t.Fatalf("counters did not advance: %v", updated.m)
	}
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	if err := cold.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	var n int
	for _, drop := range cold.entities.All() {
		if drop.Type != e.Type {
			continue
		}
		n++
		if drop.UUID != e.UUID || !menuRemoteStackEqual(drop.Item, e.Item) || drop.ItemAge != 82 || drop.PickupDelay != 4 {
			t.Fatal("edited item or counters lost on restart")
		}
	}
	if n != 1 {
		t.Fatalf("got %d saved drops", n)
	}
	delete(save.m, "Item")
	s.applyDataEntity(target, save)
	if _, ok := s.entities.GetPtr(e.ID); ok {
		t.Fatal("empty stack still present")
	}
}
