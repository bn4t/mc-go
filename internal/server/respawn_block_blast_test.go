package server

import (
	"mc-go/internal/world"
	"testing"
)

// No TNT or mob owns the damage. Block drop decay is independent of
// both of those switches. Newly generated drops miss this blast.
func TestRespawnBlockExplosionDrops(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	s.gameRules["minecraft:mob_griefing"] = "false"
	s.gameRules["minecraft:tnt_explodes"] = "false"
	s.gameRules["minecraft:block_explosion_drop_decay"] = "false"
	pos := world.Pos{X: 7, Y: 132, Z: 7}
	target := world.Pos{X: 8, Y: 132, Z: 7}
	s.dims[dimNether].w.SetBlock(target, world.Stone)
	d.w.SetBlock(target, world.BlockStateMust("dirt"))
	spawn := func(name string) *Entity {
		return s.entities.Spawn(&Entity{Type: mustEntityType("item"), Dim: d.name, X: 7.25, Y: 132, Z: 7.5, Item: ItemStack{ID: world.ItemIDs[name], Count: 1}})
	}
	star := spawn("nether_star")
	old := spawn("iron_ingot")
	s.explodeRespawnBlock(d, pos, false)
	if d.w.GetBlock(target) != world.Air || s.dims[dimNether].w.GetBlock(target) != world.Stone {
		t.Fatal("wrong blast dimension or surviving target")
	}
	if _, ok := s.entities.GetPtr(old.ID); ok {
		t.Error("existing ingot survived")
	}
	if _, ok := s.entities.GetPtr(star.ID); !ok || star.ItemHP != 5 {
		t.Error("blast-resistant star was damaged")
	}
	var count int32
	for _, e := range s.entities.All() {
		if e.Dim == d.name && e.Type == mustEntityType("item") && e.Item.ID == world.ItemIDs["dirt"] {
			count += int32(e.Item.Count)
			if e.ItemHP != 5 {
				t.Errorf("new drop health %d", e.ItemHP)
			}
		}
	}
	if count != 1 {
		t.Errorf("dirt drop count %d", count)
	}
}

func TestAnchorWaterShield(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	anchor := world.Pos{X: 7, Y: 132, Z: 7}
	if anchorWaterShield(d, anchor) {
		t.Fatal("dry anchor")
	}
	for _, near := range waterContacts(anchor) {
		for _, column := range []bool{false, true} {
			if column && near.Y > anchor.Y {
				continue
			}
			if column {
				d.w.SetBlock(posBelow(near, 1), water(t, 0))
			}
			for level := 0; level <= 15; level++ {
				block := fluidState(fluidWater, level)
				if k, n, ok := fluidOf(block); !ok || k != fluidWater || n != level {
					t.Fatalf("missing water level %d", level)
				}
				d.w.SetBlock(near, block)
				want := near.Y > anchor.Y || level == 0 || !column && level != 7
				if got := anchorWaterShield(d, anchor); got != want {
					t.Errorf("water at %v level %d column %t got %t", near, level, column, got)
				}
			}
			d.w.SetBlock(near, world.BlockStateMust("lava"))
			if anchorWaterShield(d, anchor) {
				t.Errorf("lava at %v", near)
			}
			d.w.SetBlock(near, world.Air)
			if column {
				d.w.SetBlock(posBelow(near, 1), world.Air)
			}
		}
	}
}
