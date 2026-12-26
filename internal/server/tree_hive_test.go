package server

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestTreeHiveClearance(t *testing.T) {
	s := fluidSim(t)
	d := s.dims[dimOverworld]
	log, _ := world.BlockStateOf("birch_log", nil)
	stone, _ := world.BlockStateOf("stone", nil)
	logs := []world.Pos{{Y: -59}, {Y: -58}}
	for _, p := range logs {
		s.set(d, p, log)
	}
	leaves := []world.Pos{{Y: -57}}
	candidates := []world.Pos{{X: -1, Y: -58}, {X: 1, Y: -58}, {Y: -58, Z: 1}}
	fronts := append([]world.Pos(nil), candidates...)
	for i := range fronts {
		fronts[i].Z++
		s.set(d, fronts[i], stone)
	}
	s.beehiveDecor(d, logs, leaves, 1)
	if len(d.bees) != 0 || ownerName(d, world.Pos{Y: -58, Z: -1}) == "bee_nest" {
		t.Fatal("blocked front allowed a nest")
	}
	for i, p := range candidates {
		s.set(d, fronts[i], world.Air)
		s.beehiveDecor(d, logs, leaves, 0)
		if len(d.bees) != 0 {
			t.Fatal("zero probability placed a hive")
		}
		s.beehiveDecor(d, logs, leaves, 1)
		facing, _ := world.StateProperty(d.w.GetBlock(p), "facing")
		if ownerName(d, p) != "bee_nest" || facing != "south" || len(d.bees) != 1 || d.bees[p] < 2 || d.bees[p] > 3 {
			t.Fatalf("only open exit at %v got %v, %s", p, d.bees, facing)
		}
		raw, ok := s.blockEntitySaveMap(d, p)
		if !ok {
			t.Fatalf("missing generated hive %v", p)
		}
		it := pickedBlockStack(d.w.GetBlock(p), true)
		pickHive(d.genericBE[p], d.bees[p], &it)
		if !reflect.DeepEqual(it.beeRecords(), raw["bees"]) {
			t.Fatalf("pick and save differ at %v", p)
		}
		s.set(d, p, world.Air)
		if len(d.bees) != 0 || d.genericBE[p] != nil {
			t.Fatalf("stale hive after removal %v", p)
		}
		s.set(d, fronts[i], stone)
	}
}

func TestTreeHiveReload(t *testing.T) {
	s := fluidSim(t)
	d := s.dims[dimOverworld]
	s.rng = newRandState(110)
	p := world.Pos{X: 8, Y: -59, Z: 7}
	if !s.placeFeatureName(d, "super_birch_bees", p) || len(d.bees) != 1 {
		t.Fatalf("generated %v", d.bees)
	}
	for pos, count := range d.bees {
		saved, ok := s.blockEntitySaveMap(d, pos)
		if !ok {
			t.Fatal("missing saved nest")
		}
		list := saved["bees"].(nbt.List)
		if count < 2 || count > 3 || int(count) != len(list.Items) {
			t.Fatalf("unexpected list %v", list)
		}
		s.hiveTickStep()
		s.restoreBlockEntity(d, saved)
		if got := beeOccupantRecords(d, pos); !reflect.DeepEqual(got, list.Items) {
			t.Fatalf("reload got %v expected %v", got, list.Items)
		}
		s.hiveTickStep()
		for i, v := range beeOccupantRecords(d, pos) {
			record := v.(map[string]any)
			before := list.Items[i].(map[string]any)["ticks_in_hive"].(int32)
			if before < 0 || before > 598 || record["min_ticks_in_hive"] != int32(600) || record["ticks_in_hive"] != before+1 {
				t.Fatalf("timer %d after %v", before, v)
			}
		}
	}
}
