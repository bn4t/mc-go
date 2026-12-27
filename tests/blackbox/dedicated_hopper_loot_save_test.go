//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

func TestDedicatedHopperLootSaveParity(t *testing.T) {
	runStorageSaveProbe(t, func(t *testing.T, p storageSaveProbe) {
		const loot = "minecraft:chests/simple_dungeon"
		const empty = "minecraft:empty"
		contents := []storageSaveItem{
			{0, "gunpowder", 3}, {1, "wheat", 1}, {2, "wheat", 3}, {3, "gold_ingot", 2}, {4, "pumpkin_seeds", 3},
		}
		p.block(7, "hopper{TransferCooldown:2,LootTable:'"+loot+"',LootTableSeed:92L}")
		p.block(11, "hopper{TransferCooldown:2}")
		p.block(9, "hopper{TransferCooldown:3,LootTable:'"+empty+"',LootTableSeed:92L}")
		p.block(5, "hopper")
		p.block(1, "hopper{TransferCooldown:4,LootTable:'"+loot+"',LootTableSeed:92L}")
		p.block(2, "redstone_block")
		type hopper struct {
			cooldown int32
			table    string
			items    []storageSaveItem
		}
		type group [5]hopper
		x := []int{7, 11, 9, 5, 1}
		save := func(label string, elapsed int64, live, stored group) {
			t.Helper()
			for i, h := range live {
				check := func(field, want string) {
					t.Helper()
					p.check(fmt.Sprintf("data get block %d 280 8 %s", x[i], field), fmt.Sprintf("%d, 280, 8 has the following block data: %s", x[i], want))
				}
				check("TransferCooldown", fmt.Sprint(h.cooldown))
				switch {
				case h.table != "":
					check("LootTable", fmt.Sprintf("%q", h.table))
					check("LootTableSeed", "92L")
				case len(h.items) != 0:
					check("Items[0].id", fmt.Sprintf("%q", "minecraft:"+h.items[0].id))
					check("Items[4].id", fmt.Sprintf("%q", "minecraft:"+h.items[4].id))
				default:
					check("Items", "[]")
				}
			}
			p.snapshot(t, label, elapsed, func(t *testing.T, m map[[3]int]map[string]any) {
				for i, h := range stored {
					a := m[[3]int{x[i], 280, 8}]
					if a["id"] != "minecraft:hopper" || a["TransferCooldown"] != h.cooldown {
						t.Fatalf("x=%d hopper %v want cooldown %d", x[i], a, h.cooldown)
					}
					if h.table != "" {
						if a["LootTable"] != h.table || a["LootTableSeed"] != int64(92) || a["Items"] != nil {
							t.Fatalf("x=%d pending %q got %v", x[i], h.table, a)
						}
					} else {
						if a["LootTable"] != nil || a["LootTableSeed"] != nil {
							t.Fatalf("x=%d still sealed %v", x[i], a)
						}
						checkStorageItems(t, a, h.items...)
					}
				}
			})
		}
		initial := group{{2, loot, nil}, {2, "", nil}, {3, empty, nil}, {-1, "", nil}, {4, loot, nil}}
		save("start", 0, initial, initial)
		p.step(1)
		save("first", 1, group{{1, loot, nil}, {1, "", nil}, {2, empty, nil}, {}, {3, loot, nil}}, initial)
		generated := hopper{items: contents}
		p.step(1)
		save("unpack", 2, group{generated, {}, {1, empty, nil}, {}, {2, loot, nil}}, initial)
		p.step(1)
		save("empty", 3, group{generated, {}, {}, {}, {1, loot, nil}}, initial)
		p.step(2)
		idle := group{generated, {}, {}, {}, {0, loot, nil}}
		save("idle", 5, idle, initial)
		p.block(2, "air")
		save("released", 5, idle, idle)
		p.step(1)
		active := group{generated, {}, {}, {}, generated}
		save("active", 6, active, idle)
		p.block(3, "stone")
		save("final", 6, active, active)
	})
}
