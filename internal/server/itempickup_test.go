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

func TestMobPickupOrder(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.difficulty = DifficultyNormal
	s.gameRules["minecraft:mob_griefing"] = "true"
	type pair struct{ mob, item *Entity }
	var pairs [4]pair
	for i := range pairs {
		name, stack := "sulfur_cube", "stone"
		if i >= 2 {
			name, stack = "piglin", "gold_ingot"
		}
		id, _ := world.ItemID(stack)
		x := float64(i * 6)
		m := &Entity{Dim: dimOverworld, Type: mustEntityType(name), Living: true, Health: 10, NoAI: true, NoGravity: true, CanPickUpLoot: true, PersistenceRequired: true, X: x, Y: 2}
		it := &Entity{Dim: dimOverworld, Type: mustEntityType("item"), Item: ItemStack{ID: id, Count: 1, RepairCost: 3}, PickupDelay: 1, NoGravity: true, X: x, Y: 2}
		if i%2 == 0 {
			s.entities.Spawn(m)
			s.entities.Spawn(it)
		} else {
			s.entities.Spawn(it)
			s.entities.Spawn(m)
		}
		pairs[i] = pair{m, it}
	}
	for step := 1; step <= 3; step++ {
		s.mobTickWithItems(s.itemTickBeforeMobs(true))
		s.ephemeralTickStep()
		for i, p := range pairs {
			take := 2 - i%2
			slot := byte(6)
			if i >= 2 {
				slot = equipOffHand
			}
			held := mobSlotStack(p.mob, slot)
			if step < take {
				if !held.Empty() || p.item.PickupDelay != 0 || p.item.ItemAge != 1 {
					t.Fatalf("case %d: early pickup or missed item step", i)
				}
			} else if held.Count != 1 || held.RepairCost != 3 || !p.item.Item.Empty() {
				t.Fatalf("case %d at %d got %+v", i, step, held)
			}
			_, exists := s.entities.GetPtr(p.item.ID)
			if exists != (step < take || i == 1 && step == take) {
				t.Fatalf("case %d at %d present=%v", i, step, exists)
			}
			if p.mob.EquipDelta[slot] != (step == take) {
				t.Fatalf("case %d step %d equipment delta %v", i, step, p.mob.EquipDelta)
			}
		}
	}
}

func TestPiglinPickupPriority(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.difficulty = DifficultyNormal
	s.gameRules["minecraft:mob_griefing"] = "true"
	gold, _ := world.ItemID("gold_ingot")
	stack := ItemStack{ID: gold, Count: 3, RepairCost: 4}
	add := func(name string) *Entity {
		return s.entities.Spawn(&Entity{Type: mustEntityType(name), Dim: dimOverworld, NoGravity: true, Y: 2})
	}
	p := add("piglin")
	p.Living, p.CanPickUpLoot, p.NoAI, p.Health = true, true, true, 10
	projectile := add("snowball")
	projectile.Item = stack
	expired := add("item")
	expired.Item = stack
	s.entities.Remove(expired.ID)
	s.mobItemPickup(p, []*Entity{projectile, expired})
	if !p.Equips[equipOffHand].Empty() || projectile.Item != stack || expired.Item != stack {
		t.Fatal("picked up a projectile or removed stack")
	}
	a, b := add("item"), add("item")
	a.Item, b.Item = stack, stack
	b.X = 1 // in reach, outside the two stacks' merge distance
	s.mobTickWithItems(s.itemTickBeforeMobs(true))
	if p.Equips[equipOffHand] != stack.withCount(1) || mobDropChance(p, "offhand") != 2 || a.Item.Count != 2 || b.Item.Count != 3 {
		t.Fatalf("wrong selection or count %v %v %v", p.Equips, a.Item, b.Item)
	}
	if a.ItemAge != 1 || b.ItemAge != 1 {
		t.Fatal("remaining items missed their turn")
	}
	s.mobTickWithItems(s.itemTickBeforeMobs(true))
	if a.Item.Count != 2 || b.Item.Count != 3 || len(p.EquipDelta) != 0 {
		t.Fatal("collected more while already holding gold")
	}
}
