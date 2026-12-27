package server

import (
	"reflect"
	"testing"

	"mc-go/internal/world"
)

func TestPrimedTNTTypedFields(t *testing.T) {
	s := simulationTestServer(t)
	e, ok := s.summonMobRawSpawn(s.dims[dimOverworld], "tnt", 8.5, 132, 8.5, false, false)
	if !ok {
		t.Fatal("TNT")
	}
	save := func() map[string]any { return entitySaveMap(e, s.clock.count, s.entities).m }
	defaults := save()
	tnt := map[string]any{"Name": "minecraft:tnt", "Properties": map[string]any{"unstable": "false"}}
	if defaults["fuse"] != int16(80) || defaults["explosion_power"] != nil || defaults["owner"] != nil || !reflect.DeepEqual(defaults["block_state"], tnt) {
		t.Fatalf("defaults %#v", defaults)
	}
	for _, c := range []struct {
		fuse, power any
		short       int16
		strength    float32
	}{
		{int32(70200), float64(500.5), 4664, 128}, {float64(74.9), float64(127.25), 74, 127.25},
		{int32(65535), float32(-2), -1, 0}, {int8(3), int32(0), 3, 0},
		{"21", "3", 80, 4}, {int16(22), float32(3.75), 22, 3.75},
	} {
		row := save()
		row["fuse"], row["explosion_power"] = c.fuse, c.power
		row["block_state"] = map[string]any{"Name": "minecraft:air"}
		row["owner"] = []int32{3, -4, 5, -6}
		row["UnmodeledSentinel"] = int32(13)
		s.applyEntitySave(e, row)
		got := save()
		if got["fuse"] != c.short || e.Fuse != int32(c.short) || e.tnt.power != c.strength ||
			(c.strength == 4 && got["explosion_power"] != nil) || (c.strength != 4 && got["explosion_power"] != c.strength) ||
			e.tnt.block != world.Air || !reflect.DeepEqual(got["block_state"], row["block_state"]) || !reflect.DeepEqual(got["owner"], row["owner"]) || got["UnmodeledSentinel"] != int32(13) {
			t.Fatalf("input %+v saved %#v", c, got)
		}
	}
	delete(defaults, "fuse")
	defaults["block_state"] = map[string]any{"Name": "minecraft:missing_block"}
	s.applyEntitySave(e, defaults)
	reset := save()
	if e.Fuse != 80 || e.tnt != defaultPrimedTNTData() || reset["owner"] != nil || !reflect.DeepEqual(reset["block_state"], tnt) {
		t.Fatalf("reset %#v", reset)
	}
}

func TestPrimedTNTLivePower(t *testing.T) {
	for _, c := range []struct {
		enabled string
		power   float32
		health  float32
	}{
		{"true", 0, 100}, {"true", 2, 100}, {"true", 2.25, 97.05756}, {"true", 3.75, 81.03651}, {"false", 4, 100},
	} {
		s := simulationTestServer(t)
		s.gameRules["minecraft:tnt_explodes"] = c.enabled
		d := s.dims[dimOverworld]
		victim, _ := s.summonMobRawSpawn(d, "iron_golem", 14.5, 132, 10.5, true, false)
		charge, _ := s.summonMobRawSpawn(d, "tnt", 10.5, 132, 10.5, false, false)
		row := entitySaveMap(charge, s.clock.count, s.entities).m
		row["fuse"], row["explosion_power"], row["NoGravity"] = int32(1), c.power, int8(1)
		s.applyEntitySave(charge, row)
		s.tntEntityTick(charge)
		if _, ok := s.entities.GetPtr(charge.ID); ok || victim.Health != c.health {
			t.Errorf("case %+v retained %t health %v", c, ok, victim.Health)
		}
	}
}
