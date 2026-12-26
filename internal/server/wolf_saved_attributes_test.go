package server

import (
	"testing"

	"mc-go/internal/nbt"
)

func TestWolfSavedAttributeInstances(t *testing.T) {
	for _, tc := range []struct {
		tag         string
		tamed       bool
		max, health float32
		touched     bool
	}{
		{`{Health:20f}`, false, 8, 8, true},
		{`{Owner:[I;1,2,3,4],Health:20f}`, true, 8, 8, false},
		{`{Owner:[I;0,0,0,0],attributes:[]}`, true, 8, 8, false},
		{`{Owner:[I;1,2,3],attributes:[{id:"minecraft:max_health",base:20d}],Health:40f}`, false, 8, 20, true},
		{`{Owner:[I;1,2,3,4],attributes:[{id:"minecraft:max_health",base:20d}],Health:40f}`, true, 20, 20, true},
		{`{Owner:8b,attributes:[{id:"minecraft:max_health",base:13d}]}`, false, 8, 13, true},
	} {
		s := nativeSaveTestServer(t)
		enforceSession(t, s, "P")
		s.runSummon("P", []string{"wolf", "3", "-59", "7", tc.tag})
		e := wolfProbeBody(t, s)
		check := func(label string) {
			t.Helper()
			if e.tamed != tc.tamed || e.Health != tc.health || e.MaxHealth != tc.max || e.AttrTouched["max_health"] != tc.touched {
				t.Fatalf("%s after %s tamed %v health %g max %g attributes %v", tc.tag, label, e.tamed, e.Health, e.MaxHealth, e.AttrTouched)
			}
			list := entitySaveMap(e, s.clock.count, s.entities).m["attributes"].(nbt.List)
			if (len(list.Items) > 0) != tc.touched {
				t.Fatalf("wrong saved attributes %#v", list)
			}
		}
		check("summon")
		if tc.health <= tc.max {
			save := entitySaveMap(e, 0, s.entities).m
			save["Silent"] = int8(1)
			s.applyEntitySave(e, save)
			check("unrelated edit")
			save["Owner"] = []int32{4, 5}
			s.applyEntitySave(e, save)
			if e.tamed || e.MaxHealth != 8 || !e.AttrTouched["max_health"] {
				t.Fatal("malformed owner retained base")
			}
		}
	}
}
