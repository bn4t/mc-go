package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestPiglinNuggetStorageGate(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.difficulty = DifficultyNormal
	nugget := ItemStack{ID: world.ItemIDs["gold_nugget"], Count: 4, RepairCost: 2}
	p := &Entity{Type: mustEntityType("piglin"), Living: true, CanPickUpLoot: true, NoAI: true, Health: 10}
	for range piglinInventorySize {
		p.storePiglinStack(ItemStack{ID: world.ItemIDs["stone"], Count: 64})
	}
	if s.mobWantsItem(p, nugget) {
		t.Fatal("empty hand bypassed a full inventory")
	}
	p.PiglinInventory[6] = nugget.withCount(63)
	other := nugget
	other.RepairCost = 3
	if s.mobWantsItem(p, other) || !s.mobWantsItem(p, nugget) {
		t.Fatal("storage admission ignored components")
	}
	if p.PiglinInventory[6].Count != 63 {
		t.Fatal("admission mutated inventory")
	}
	if v := p.storePiglinStack(nugget); v != nugget.withCount(3) || p.PiglinInventory[6].Count != 64 || s.mobWantsItem(p, nugget) {
		t.Fatalf("overflow %+v, stored %+v", v, p.PiglinInventory[6])
	}
}

func TestPiglinNuggetDrops(t *testing.T) {
	for _, tc := range []struct {
		main bool
		room int32
	}{{false, 0}, {true, 1}, {true, 4}} {
		s := nativeSaveTestServer(t)
		s.difficulty = DifficultyNormal
		s.gameRules["minecraft:mob_griefing"] = "true"
		p := s.entities.Spawn(&Entity{Type: mustEntityType("piglin"), Living: true, CanPickUpLoot: true, NoAI: true, NoGravity: true, Health: 10, Dim: dimOverworld, X: .5, Y: 10, Z: .5})
		nugget := ItemStack{ID: world.ItemIDs["gold_nugget"], Count: 4, RepairCost: 2}
		gold := ItemStack{ID: world.ItemIDs["gold_ingot"], Count: 1}
		p.setMobEquipment(equipOffHand, gold)
		if tc.main {
			p.setMobEquipment(equipMainHand, ItemStack{ID: world.ItemIDs["golden_sword"], Count: 1})
			p.storePiglinStack(nugget.withCount(64 - tc.room))
			for range 7 {
				p.storePiglinStack(ItemStack{ID: world.ItemIDs["stone"], Count: 64})
			}
		}
		source := s.entities.Spawn(&Entity{Type: mustEntityType("item"), Dim: p.Dim, X: p.X, Y: p.Y, Z: p.Z, Item: nugget})
		s.mobItemPickup(p, []*Entity{source})
		if _, ok := s.entities.GetPtr(source.ID); ok || !source.Item.Empty() || p.Equips[equipOffHand] != gold {
			t.Fatal("source not retired or lost offhand")
		}
		drops := 0
		for _, e := range s.entities.All() {
			if e.Type != source.Type {
				continue
			}
			drops++
			if !tc.main || e.Item.Count != 4-tc.room || !e.Item.Empty() && e.Item.RepairCost != 2 || e.PickupDelay != 10 || s.itemThrowerID(&e) != p.ID || !e.HasThrowerUUID || e.ThrowerUUID != p.UUID {
				t.Fatalf("room %d drop stack %+v delay %d thrower %d", tc.room, e.Item, e.PickupDelay, e.Thrower)
			}
		}
		if !tc.main {
			if drops != 0 || !p.PersistenceRequired || p.Equips[equipMainHand] != nugget || mobDropChance(p, "mainhand") != 2 {
				t.Fatal("failed to equip whole stack")
			}
			continue
		}
		if drops != 1 || p.PersistenceRequired || p.PiglinInventory[0] != nugget.withCount(64) {
			t.Fatalf("stored wrong count or minted %d drops", drops)
		}
		s.itemTickStep()
		for _, e := range s.entities.All() {
			if e.Type == source.Type && e.Item.Empty() {
				t.Fatal("empty remainder survived a tick")
			}
		}
	}
}
