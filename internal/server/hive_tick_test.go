package server

import (
	"math"
	"reflect"
	"strconv"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestHiveTickReload(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	s.setDayTime(6000)
	s.runSetblock("", []string{"8", "-60", "8", `beehive[honey_level=4,facing=east]{bees:[{entity_data:{id:"bee",NoAI:1b,HasNectar:1b},ticks_in_hive:4,min_ticks_in_hive:4},{entity_data:{id:"cow"},ticks_in_hive:6,min_ticks_in_hive:0},{entity_data:{id:"bee",NoAI:1b,data:{q:1,a:2}},ticks_in_hive:9,min_ticks_in_hive:10}]}`, "strict"})
	check := func(want ...int32) {
		t.Helper()
		list := beeOccupantRecords(d, pos)
		if len(list) != len(want) || int(d.bees[pos]) != len(want) {
			t.Fatalf("list %v count %d", list, d.bees[pos])
		}
		for i, v := range list {
			if v.(map[string]any)["ticks_in_hive"] != want[i] {
				t.Fatalf("ticks %v want %v", list, want)
			}
		}
		it := pickedBlockStack(d.w.GetBlock(pos), true)
		pickHive(d.genericBE[pos], d.bees[pos], &it)
		if !reflect.DeepEqual(it.beeRecords().Items, list) {
			t.Fatalf("picked stale data %v", it.beeRecords())
		}
	}
	check(4, 6, 9)
	s.hiveTickStep()
	check(5, 7, 10)
	before, ok := s.blockEntitySaveMap(d, pos)
	if !ok {
		t.Fatal("missing hive")
	}
	s.hiveTickStep()
	check(8, 11)
	if honey, _ := world.StateProperty(d.w.GetBlock(pos), "honey_level"); honey != "5" {
		t.Fatalf("honey %s", honey)
	}
	s.hiveTickStep()
	check(9)
	if beeOccupantRecords(d, pos)[0].(map[string]any)["entity_data"].(map[string]any)["id"] != "minecraft:cow" {
		t.Fatal("released wrong occupant")
	}
	s.restoreBlockEntity(d, before)
	check(5, 7, 10)
	s.hiveTickStep()
	check(8, 11)
	if honey, _ := world.StateProperty(d.w.GetBlock(pos), "honey_level"); honey != "5" {
		t.Fatalf("overfilled %s", honey)
	}
}

func TestHiveTickAdmission(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.ViewDistance, s.SimulationDistance = 6, 2
	p := placeSession(t, s, "HiveLoad", 8.5, -60, 5.5)
	p.active.Store(true)
	p.spawned.Store(true)
	d := s.dims[dimOverworld]
	for _, x := range []int{8, 56, 72, 152} {
		pos := world.Pos{X: x, Y: -60, Z: 8}
		state := world.BlockItemStates[world.ItemIDs["beehive"]]
		d.w.SetBlock(pos, state)
		s.restoreGenericBlockEntity(d, pos, hiveBlockID, map[string]any{"bees": nbt.List{Elem: nbt.TagCompound, Items: []any{defaultBeeRecord()}}})
	}
	check := func(values ...int32) {
		t.Helper()
		for i, x := range []int{8, 56, 72, 152} {
			list := beeOccupantRecords(d, world.Pos{X: x, Y: -60, Z: 8})
			if len(list) != 1 || list[0].(map[string]any)["ticks_in_hive"] != values[i] {
				t.Fatalf("x %d got %v want %d", x, list, values[i])
			}
		}
	}
	s.hiveTickStep()
	check(1, 1, 0, 0)
	s.ViewDistance, s.SimulationDistance = 2, 6
	s.hiveTickStep()
	check(2, 2, 0, 0)
	s.forceLoadSet(dimOverworld)[chunkLong(9, 0)] = true
	s.hiveTickStep()
	check(3, 3, 0, 1)
}

func TestHiveReleaseAge(t *testing.T) {
	pos := world.Pos{X: -3, Y: 20, Z: -11}
	for _, tc := range []struct {
		age, ticks      int32
		locked          bool
		want, remaining int32
	}{
		{-20, 2, false, -18, 48}, {5, 10, false, 0, 40}, {30, 10, false, 20, 40}, {-3, 70, false, 0, 0}, {-19, 30, true, -19, 20}, {6, -1, false, 7, 51}, {-12, -1, false, -13, 51}, {0, 3, false, 0, 47},
	} {
		data := map[string]any{"Age": tc.age, "InLove": int32(50), "AgeLocked": nbtBool(tc.locked), "hive_pos": []int32{0, 0, 0}, "Motion": nbt.List{}, "TicksSincePollination": int32(22), "UUID": []int32{1, 2, 3, 4}, "CannotEnterHiveTicks": int32(100), "Tags": nbt.List{Elem: nbt.TagString, Items: []any{"Cedar"}}}
		fields := releasedBeeData(data, pos, tc.ticks)
		if fields["Age"] != tc.want || fields["InLove"] != tc.remaining || !nbtTruth(fields["NoGravity"]) || !reflect.DeepEqual(fields["hive_pos"], []int32{-3, 20, -11}) {
			t.Fatalf("case %v got %v", tc, fields)
		}
		for _, k := range []string{"UUID", "Motion", "TicksSincePollination", "CannotEnterHiveTicks"} {
			if _, ok := fields[k]; ok {
				t.Fatalf("inherited %s", k)
			}
		}
		fields["Tags"].(nbt.List).Items[0] = "Spruce"
		if data["Tags"].(nbt.List).Items[0] != "Cedar" {
			t.Fatal("fields shared")
		}
	}
}

func TestHiveClockBounds(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	for _, tm := range []int64{0, 12541, 12542, 23459, 23460, 24000, 36542, 47459} {
		s.setDayTime(tm)
		want := tm%24000 >= 12542 && tm%24000 < 23460
		if s.beeStayInHive(d) != want || s.beeStayInHive(s.dims[dimNether]) || s.beeStayInHive(s.dims[dimEnd]) {
			t.Fatalf("time %d", tm)
		}
	}
	s.setDayTime(6000)
	s.runSetblock("", []string{"8", "-60", "8", `bee_nest[facing=east]{bees:[{entity_data:{id:"bee"},ticks_in_hive:2147483647,min_ticks_in_hive:2147483647}]}`, "strict"})
	s.hiveTickStep()
	if got := beeOccupantRecords(d, pos)[0].(map[string]any)["ticks_in_hive"]; got != int32(math.MinInt32) {
		t.Fatalf("rollover %v", got)
	}
	for level := 0; level <= 5; level++ {
		blk, _ := world.WithProperty(d.w.GetBlock(pos), "honey_level", strconv.Itoa(level))
		d.w.SetBlock(pos, blk)
		s.addHiveHoney(d, pos, blk)
		amount, _ := world.StateProperty(d.w.GetBlock(pos), "honey_level")
		got, _ := strconv.Atoi(amount)
		if got < min(level+1, 5) || got > min(level+2, 5) {
			t.Fatalf("level %d became %d", level, got)
		}
	}
}

func TestHiveExitKeyOrder(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	s.setDayTime(6000)
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	s.runSetblock("", []string{"8", "-60", "8", `beehive[facing=east]{components:{"minecraft:block_state":{q:"3",a:"2"}},bees:[{entity_data:{id:"bee",NoAI:1b,data:[{z:1,a:2}]},ticks_in_hive:3,min_ticks_in_hive:1},{entity_data:{id:"bee",NoAI:1b,Tags:["Stayed"]},ticks_in_hive:1,min_ticks_in_hive:1}]}`, "strict"})
	g := d.genericBE[pos]
	if g == nil || len(g.hiveKeys) != 4 {
		t.Fatal("missing component or occupant orders")
	}
	var wire string
	for i, n := range []int{4, 2, 1} {
		if i > 0 {
			s.hiveTickStep()
		}
		got := pickedBlockStack(d.w.GetBlock(pos), true)
		pickHive(g, d.bees[pos], &got)
		if i == 0 {
			wire = got.stateWire
		}
		if wire == "" || got.stateWire != wire || len(g.hiveKeys) != n || int(got.Bees) != 2-i {
			t.Fatalf("step %d state %x occupants %d orders %d", i, got.stateWire, got.Bees, len(g.hiveKeys))
		}
	}
}
