package server

import (
	"fmt"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestWolfTameHealthTransition(t *testing.T) {
	for _, tc := range []struct {
		modifier    int
		health, max float32
	}{
		{0, 40, 40}, {6, 40, 46}, {-4, 36, 36},
	} {
		s := nativeSaveTestServer(t)
		p, _ := enforceSession(t, s, "Pilot")
		p.setMode(GameModeCreative)
		p.inv[36] = ItemStack{ID: world.ItemIDs["bone"], Count: 64}
		tag := "{NoAI:1b,Health:2f}"
		if tc.modifier != 0 {
			tag = fmt.Sprintf(`{NoAI:1b,Health:2f,attributes:[{id:"minecraft:max_health",base:12d,modifiers:[{id:"test:bonus",amount:%dd,operation:"add_value"}]}]}`, tc.modifier)
		}
		s.runSummon("Pilot", []string{"wolf", "3", "-59", "7", tag})
		e := wolfProbeBody(t, s)
		if e.tamed || e.AttrBase["max_health"] != 8 {
			t.Fatalf("expected a wild wolf, got %v", e.AttrBase)
		}
		for try := 0; try < 96 && !e.tamed; try++ {
			if !s.tameAnimal(p, e.ID, 0) {
				t.Fatal("bone interaction failed")
			}
		}
		check := func(step string) {
			t.Helper()
			if !e.tamed || e.ownerUUID != p.uuid || !e.Sitting || e.AttrBase["max_health"] != 40 || e.MaxHealth != tc.max || e.Health != tc.health {
				t.Fatalf("%s modifier %d tamed %v sitting %v owner %x base %g max %g health %g", step, tc.modifier, e.tamed, e.Sitting, e.ownerUUID, e.AttrBase["max_health"], e.MaxHealth, e.Health)
			}
		}
		check("interact")
		refreshMaterializedMobMaxHealth(e)
		check("admitted frame")
		save := entitySaveMap(e, 0, s.entities).m
		attrs := save["attributes"].(nbt.List)
		if len(attrs.Items) != 1 || attrs.Items[0].(map[string]any)["base"] != float64(40) {
			t.Fatalf("saved attributes %#v", attrs)
		}
		save["Silent"] = int8(1)
		s.applyEntitySave(e, save)
		check("reload")
		delete(save, "Owner")
		s.applyEntitySave(e, save)
		if e.tamed || e.AttrBase["max_health"] != 8 || e.Health != tc.health {
			t.Fatalf("removal tamed %v base %g health %g", e.tamed, e.AttrBase["max_health"], e.Health)
		}
		refreshMaterializedMobMaxHealth(e)
		if want := float32(8 + tc.modifier); e.Health != want || e.MaxHealth != want {
			t.Fatalf("removal after refresh got %g/%g want %g", e.Health, e.MaxHealth, want)
		}
	}
}
