//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
)

func TestDedicatedStorageCommandSaveParity(t *testing.T) {
	runStorageSaveProbe(t, func(t *testing.T, p storageSaveProbe) {
		p.machines()
		p.block(5, "chest")
		var elapsed int64
		replace := func(x int, it storageSaveItem, display string) {
			t.Helper()
			p.step(1)
			elapsed++
			arg := it.id
			if it.count > 0 {
				arg += fmt.Sprintf(" %d", it.count)
			}
			p.check(fmt.Sprintf("item replace block %d 280 8 container.%d with %s", x, it.slot, arg), fmt.Sprintf("Replaced a slot at %d, 280, 8 with [%s]", x, display))
			if it.count == 0 {
				p.check(fmt.Sprintf("data get block %d 280 8 Items[0].Slot", x), fmt.Sprintf("%d, 280, 8 has the following block data: 1b", x))
				return
			}
			prefix := fmt.Sprintf("data get block %d 280 8 Items[{Slot:%db}].", x, it.slot)
			out := fmt.Sprintf("%d, 280, 8 has the following block data: ", x)
			p.check(prefix+"id", out+fmt.Sprintf("%q", "minecraft:"+it.id))
			p.check(prefix+"count", out+fmt.Sprint(it.count))
		}
		iron := storageSaveItem{0, "raw_iron", 4}
		more := storageSaveItem{0, "raw_iron", 9}
		gold := storageSaveItem{0, "raw_gold", 3}
		fuel := storageSaveItem{1, "coal", 3}
		product := storageSaveItem{2, "iron_ingot", 2}
		stone := storageSaveItem{0, "stone", 12}
		apple := storageSaveItem{0, "apple", 2}
		var chest, hopper []storageSaveItem
		save := func(label string, live, stored storageClocks, input ...storageSaveItem) {
			t.Helper()
			p.flush(t, label, elapsed, live, stored, func(t *testing.T, m map[[3]int]map[string]any) {
				c, f, h := m[[3]int{5, 280, 8}], m[[3]int{7, 280, 8}], m[[3]int{11, 280, 8}]
				if c["id"] != "minecraft:chest" {
					t.Fatalf("chest %v", c)
				}
				checkStorageItems(t, c, chest...)
				checkStorageItems(t, f, input...)
				checkStorageItems(t, h, hopper...)
				if used, ok := f["RecipesUsed"].(map[string]any); !ok || len(used) != 0 {
					t.Fatal("result set by command earned credit", f)
				}
			})
		}
		first := storageClocks{177, 500, 100}
		save("start", first, first, iron)
		replace(11, stone, "Stone")
		save("hopper", storageClocks{178, 499, 99}, first, iron)
		replace(5, apple, "Apple")
		chest, hopper = []storageSaveItem{apple}, []storageSaveItem{stone}
		changed := storageClocks{179, 498, 98}
		save("chest", changed, changed, iron)
		replace(7, fuel, "Coal")
		save("fuel", storageClocks{180, 497, 97}, changed, iron)
		replace(7, product, "Iron Ingot")
		save("output", storageClocks{181, 496, 96}, changed, iron)
		replace(7, more, "Raw Iron")
		save("count", storageClocks{182, 495, 95}, changed, iron)
		replace(7, more, "Raw Iron")
		save("identical", storageClocks{183, 494, 94}, changed, iron)
		replace(7, gold, "Raw Gold")
		save("change", storageClocks{0, 493, 93}, storageClocks{0, 493, 93}, gold, fuel, product)
		replace(7, storageSaveItem{0, "air", 0}, "Air")
		save("empty", storageClocks{0, 492, 92}, storageClocks{0, 492, 92}, fuel, product)
		replace(7, more, "Raw Iron")
		save("ore", storageClocks{0, 491, 91}, storageClocks{0, 491, 91}, more, fuel, product)
		p.block(2, "stone")
		save("final", storageClocks{0, 491, 91}, storageClocks{0, 491, 91}, more, fuel, product)
	})
}

func TestDedicatedStorageCommandSignalParity(t *testing.T) {
	runStorageSaveProbe(t, func(t *testing.T, p storageSaveProbe) {
		p.machines()
		p.block(5, "chest")
		positions := []int{4, 6, 10}
		for _, x := range positions {
			p.check(fmt.Sprintf("setblock %d 279 8 stone", x), fmt.Sprintf("Changed the block at %d, 279, 8", x))
			p.block(x, "comparator[facing=east]")
		}
		p.step(4)
		type signals [3]int
		check := func(values signals) {
			t.Helper()
			for i, x := range positions {
				p.check(fmt.Sprintf("data get block %d 280 8 OutputSignal", x), fmt.Sprintf("%d, 280, 8 has the following block data: %d", x, values[i]))
			}
		}
		var current signals
		check(current)
		for _, tc := range []struct {
			x, slot    int
			item, name string
			after      signals
		}{
			{11, 0, "stone 64", "Stone", signals{}},
			{7, 1, "coal 64", "Coal", signals{}},
			{7, 2, "iron_ingot 64", "Iron Ingot", signals{}},
			{7, 0, "raw_iron 64", "Raw Iron", signals{}},
			// Powering the chest's comparator also wakes the adjacent furnace reader.
			{5, 0, "apple 64", "Apple", signals{1, 15, 0}},
			{7, 0, "raw_gold 2", "Raw Gold", signals{1, 10, 0}},
		} {
			p.check(fmt.Sprintf("item replace block %d 280 8 container.%d with %s", tc.x, tc.slot, tc.item), fmt.Sprintf("Replaced a slot at %d, 280, 8 with [%s]", tc.x, tc.name))
			check(current)
			p.step(1)
			check(current)
			p.step(1)
			check(tc.after)
			current = tc.after
		}
		// A neighbor change gives the hopper reader an independent wake.
		p.block(9, "stone")
		check(current)
		p.step(1)
		check(current)
		p.step(1)
		check(signals{1, 10, 3})
	})
}
