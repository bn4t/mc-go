package server

import (
	"bytes"
	"reflect"
	"testing"

	"mc-go/internal/world"
)

func TestProjectileItemFields(t *testing.T) {
	s := simulationTestServer(t)
	for _, tc := range []struct{ kind, item string }{
		{"fireball", "fire_charge"},
		{"small_fireball", "fire_charge"},
		{"snowball", "snowball"},
		{"egg", "egg"},
		{"experience_bottle", "experience_bottle"},
		{"ender_pearl", "ender_pearl"},
		{"splash_potion", "splash_potion"},
		{"lingering_potion", "lingering_potion"},
	} {
		e := s.entities.Spawn(&Entity{Type: mustEntityType(tc.kind), Dim: dimOverworld, Y: 150})
		for _, row := range []struct {
			id    string
			count int32
			want  string
		}{
			{"air", 3, tc.item}, {"absent_item", 1, tc.item}, {"diamond", 0, "diamond"}, {"coal", 100, "coal"}, {"stone", -1, "stone"}, {"apple", 19, "apple"},
		} {
			save := entitySaveMap(e, 0, s.entities).m
			save["Item"] = map[string]any{"id": "minecraft:" + row.id, "count": row.count}
			s.applyEntitySave(e, save)
			id, ok := world.ItemID(row.want)
			if !ok || e.Item.ID != id || e.Item.Count != 1 || !bytes.Equal(e.dataSync, encodeItemMetadata(ItemStack{ID: id, Count: 1})) {
				t.Fatalf("%s %s %d got %s x%d metadata %x", tc.kind, row.id, row.count, mustItemName(e.Item.ID), e.Item.Count, e.dataSync)
			}
			got := entitySaveMap(e, 0, s.entities).m["Item"]
			if !reflect.DeepEqual(got, map[string]any{"id": "minecraft:" + row.want, "count": int32(1)}) {
				t.Fatal(tc, got)
			}
		}
	}
}

func TestProjectilePotionReload(t *testing.T) {
	for _, kind := range []string{"splash_potion", "lingering_potion"} {
		e := &Entity{Type: mustEntityType(kind)}
		raw := map[string]any{"id": "minecraft:" + kind, "count": int32(4), "components": map[string]any{"minecraft:potion_contents": map[string]any{"potion": "minecraft:swiftness"}}}
		e.loadProjectileItem(kind, raw)
		if e.splashPotion != "swiftness" || e.Item.Count != 1 || len(potionStackEffects(projectilePotionStack(e))) == 0 {
			t.Fatal(kind, e.splashPotion, e.Item.Count)
		}
		e.loadProjectileItem(kind, map[string]any{"id": "minecraft:stone"})
		if e.splashPotion != "" || len(potionStackEffects(projectilePotionStack(e))) != 0 {
			t.Fatal(kind, "retained swiftness")
		}
	}
}

func TestProjectileWithoutItem(t *testing.T) {
	s := simulationTestServer(t)
	for _, kind := range []string{"llama_spit", "dragon_fireball", "wither_skull", "shulker_bullet", "wind_charge", "breeze_wind_charge"} {
		e := s.entities.Spawn(&Entity{Type: mustEntityType(kind), Dim: dimOverworld, Y: 150})
		save := entitySaveMap(e, 0, s.entities).m
		for _, key := range []string{"Item", "item"} {
			save[key] = map[string]any{"id": "minecraft:apple", "count": int32(5)}
		}
		s.applyEntitySave(e, save)
		got := entitySaveMap(e, 0, s.entities).m
		if !e.Item.Empty() || got["Item"] != nil || got["item"] != nil {
			t.Fatal(kind, got["Item"], got["item"])
		}
	}
}
