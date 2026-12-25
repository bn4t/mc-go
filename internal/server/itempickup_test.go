package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestSulfurCubePickupFrame(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"sulfur_cube", "1", "2", "1", `{Size:0,NoGravity:1b,NoAI:1b,drop_chances:{head:0.5f}}`})
	var cube *Entity
	for _, e := range s.entities.All() {
		if e.Type == mustEntityType("sulfur_cube") {
			cube, _ = s.entities.GetPtr(e.ID)
		}
	}
	if cube == nil {
		t.Fatal("missing sulfur cube")
	}
	stone, _ := world.ItemID("stone")
	stack := ItemStack{ID: stone, Count: 3, RepairCost: 7}
	it := s.spawnItemDropAt(cube.Dim, cube.X, cube.Y, cube.Z, stack)
	s.gameRules["minecraft:mob_griefing"] = "false"
	s.mobTickStep()
	s.gameRules["minecraft:mob_griefing"] = "true"
	it.PickupDelay = 1
	s.mobTickStep()
	if !cube.BodyItem.Empty() || it.Item != stack {
		t.Fatal("ignored rule or delay")
	}
	it.PickupDelay = 0
	s.mobTickStep()
	one := stack.withCount(1)
	if cube.BodyItem != one || it.Item != stack.withCount(2) || len(cube.EquipDelta) != 1 || !cube.EquipDelta[6] || mobDropChance(cube, "body") != 2 || mobDropChance(cube, "head") != .5 {
		t.Fatal("pickup lost a component, chance or equipment update")
	}
	s.mobTickStep()
	if len(cube.EquipDelta) != 0 || cube.BodyItem != one || it.Item.Count != 2 {
		t.Fatal("did not flush exactly once")
	}
	// A guaranteed equipment drop survives even a non-player death.
	s.gameRules["minecraft:mob_drops"] = "false"
	s.spawnMobLoot(cube, nil)
	dropped := 0
	for _, e := range s.entities.All() {
		if e.ID != it.ID && !e.Item.Empty() {
			if e.Item != one {
				t.Fatalf("wrong drop %+v", e.Item)
			}
			dropped++
		}
	}
	if dropped != 1 || !cube.BodyItem.Empty() {
		t.Fatalf("drops=%d body=%+v", dropped, cube.BodyItem)
	}
}

func TestSulfurCubePickupEligibility(t *testing.T) {
	s := nativeSaveTestServer(t)
	stone, _ := world.ItemID("stone")
	m := &Entity{Type: mustEntityType("sulfur_cube"), Living: true, Health: 1, Dim: "minecraft:overworld", Silent: true}
	spawn := func() *Entity { return s.spawnItemDropAt(m.Dim, 0, 0, 0, ItemStack{ID: stone, Count: 1}) }
	wrong, dormant, below, ok, extra := spawn(), spawn(), spawn(), spawn(), spawn()
	wrong.Dim = "minecraft:the_nether"
	dormant.Dormant = true
	below.Y = -.25
	items := []*Entity{wrong, dormant, below, ok, extra}
	m.Dying = true
	s.mobItemPickup(m, items)
	m.Dying = false
	m.Health = 0
	s.mobItemPickup(m, items)
	m.Health = 1
	if !m.BodyItem.Empty() {
		t.Fatal("dead cube accepted an item")
	}
	s.mobItemPickup(m, items)
	if m.BodyItem.ID != stone || !ok.Item.Empty() {
		t.Fatal("did not take the first eligible stack")
	}
	for _, it := range items {
		_, present := s.entities.Get(it.ID)
		if present != (it != ok) || it.Item.Empty() != (it == ok) {
			t.Fatalf("wrong item removed %d", it.ID)
		}
	}
}
