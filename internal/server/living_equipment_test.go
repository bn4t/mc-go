package server

import (
	"maps"
	"testing"

	"mc-go/internal/world"
)

func TestLivingEquipmentSlots(t *testing.T) {
	e := &Entity{Living: true, Type: mustEntityType("piglin")}
	gear := map[string]any{}
	for i, slot := range equipSlotNames {
		gear[slot] = map[string]any{"id": "minecraft:stone", "count": int32(i + 1)}
	}
	e.loadLivingEquipment(gear)
	stone, _ := world.ItemID("stone")
	for i := range equipSlotNames {
		if it := mobSlotStack(e, byte(i)); it.ID != stone || it.Count != int32(i+1) || !e.EquipDelta[byte(i)] {
			t.Fatalf("initial slot %d got %d x%d, updates %v", i, it.ID, it.Count, e.EquipDelta)
		}
	}
	e.EquipDelta = nil
	e.loadLivingEquipment(entitySaveMap(e, 0, nil).m["equipment"])
	if len(e.EquipDelta) > 0 {
		t.Fatalf("unchanged save dirtied %v", e.EquipDelta)
	}
	gear["mainhand"] = map[string]any{"id": "minecraft:stone", "count": int32(99)}
	gear["head"] = map[string]any{"id": "minecraft:invalid"}
	gear["body"] = map[string]any{"id": "minecraft:stone", "count": int32(100)}
	delete(gear, "saddle")
	e.loadLivingEquipment(gear)
	if !maps.Equal(e.EquipDelta, map[byte]bool{0: true, 5: true, 6: true, 7: true}) || !e.SaddleItem.Empty() || e.BodyItem.Count != 1 || e.Equips[0].Count != 99 || !e.Equips[5].Empty() {
		t.Fatalf("replacement deltas %v", e.EquipDelta)
	}
	e.loadLivingEquipment(int8(1))
	if entitySaveMap(e, 0, nil).m["equipment"] != nil || len(e.Equips) != 0 || !e.BodyItem.Empty() {
		t.Fatal("bad tag retained equipment")
	}
}

func TestLivingEquipmentPassengerReload(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"pig", "1", "2", "1", `{NoAI:1b,NoGravity:1b,equipment:{saddle:{id:"minecraft:saddle",count:1}},Passengers:[{id:"minecraft:piglin",NoAI:1b,IsImmuneToZombification:1b,equipment:{mainhand:{id:"minecraft:iron_sword",count:1,components:{"minecraft:damage":6}},offhand:{id:"minecraft:gold_ingot",count:3,components:{"minecraft:custom_name":"Old","minecraft:repair_cost":4}},body:{id:"minecraft:stone",count:2}},drop_chances:{offhand:2f}}]}`})
	check := func(s *Server) {
		t.Helper()
		var mount, rider int32
		for _, e := range s.entities.All() {
			switch e.Type {
			case mustEntityType("pig"):
				if len(e.Passengers) != 1 || mustItemName(e.SaddleItem.ID) != "saddle" {
					t.Fatalf("mount %d lost saddle or passenger", e.ID)
				}
				mount = e.ID
			case mustEntityType("piglin"):
				rider = e.Riding
				main, off := e.Equips[equipMainHand], e.Equips[equipOffHand]
				if mustItemName(main.ID) != "iron_sword" || main.Damage != 6 || mustItemName(off.ID) != "gold_ingot" || off.Count != 3 || off.Name != "Old" || off.RepairCost != 4 || e.DropChances["offhand"] != 2 || mustItemName(e.BodyItem.ID) != "stone" || e.BodyItem.Count != 2 || e.ExtraNBT["equipment"] != nil {
					t.Fatalf("passenger main %d damage %d, offhand %d x%d name %q cost %d, chance %v, body %d x%d", main.ID, main.Damage, off.ID, off.Count, off.Name, off.RepairCost, e.DropChances, e.BodyItem.ID, e.BodyItem.Count)
				}
			}
		}
		if mount == 0 || rider != mount {
			t.Fatalf("mount %d, riding %d", mount, rider)
		}
	}
	check(s)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	if err := cold.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	check(cold)
}
