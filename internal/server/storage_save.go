package server

import (
	"sync"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// The simulation keeps counting down between saves. A native chunk
// becomes eligible for new timer values when its blocks or inventories
// change. Countdown updates alone leave those values on disk.
type storageSave struct {
	columns  sync.Map // [2]int -> *savedStorageColumn
	watching *world.World
}

type savedStorageColumn struct {
	written *storageSaveResult
	blocks  map[world.Pos]savedStorageBlock
}

// Only the simulation owner publishes a successful capture. A mutation
// during the write removes its column immediately. Finishing the old
// write cannot put that column back.
type storageSaveResult struct{ ok bool }

type savedStorageBlock struct {
	kind      string
	remaining int32
	cook      int16
	lootTable string
	lootSeed  int64
	items     *nbt.List
}

func (d *dimension) storageChanged(p world.Pos) {
	d.storageSave.columns.Delete([2]int{p.X >> 4, p.Z >> 4})
}

// A slot command may change only the live inventory. Remember the contents
// before the first such edit, and only for machines with a saved or pending
// record. Any ordinary inventory or block change discards the whole column.
func (d *dimension) retainCommandSlots(p world.Pos, slots []ItemStack) {
	prior, _ := d.storageSave.columns.Load([2]int{p.X >> 4, p.Z >> 4})
	col, _ := prior.(*savedStorageColumn)
	if col == nil {
		return
	}
	block, ok := col.blocks[p]
	if !ok || block.items != nil || block.lootTable != "" {
		return
	}
	items := cloneNativeNBT(itemsNBT(slots)).(nbt.List)
	block.items = &items
	col.blocks[p] = block
}

func (saved savedStorageBlock) apply(row map[string]any) {
	if saved.items != nil {
		row["Items"] = cloneNativeNBT(*saved.items)
	}
	if saved.kind == "minecraft:hopper" {
		row["TransferCooldown"] = saved.remaining
		// An idle transfer attempt can unpack loot without moving an item.
		// Until a chunk edit, a reload still sees the original sealed table.
		if saved.lootTable != "" {
			delete(row, "Items")
			delete(row, "LootTableSeed")
			blockEntityContainerContents(row, nil, saved.lootTable, saved.lootSeed)
		}
	} else {
		row["lit_time_remaining"] = int16(saved.remaining)
		row["cooking_time_spent"] = saved.cook
	}
}

// SetChangeHook runs on the mutator, possibly outside the simulation.
// It may invalidate a column but never reads that column's timers.
func (s *Server) watchColumnEdits(d *dimension) {
	w := d.w
	w.SetChangeHook(func(p world.Pos) {
		d.storageChanged(p)
		s.spawnColumnDirty(w, p)
	})
}

// Apply the saved machine state to detached rows.
// Leave menu data, /data queries and all runtime counters untouched.
// A nil result is a read-only snapshot with no write to acknowledge.
func (s *Server) storageSaveRows(d *dimension, rows []map[string]any, result *storageSaveResult) []map[string]any {
	for _, row := range rows {
		kind, _ := row["id"].(string)
		var record savedStorageBlock
		switch kind {
		case "minecraft:hopper":
			record.remaining = nbtNumberOr(row["TransferCooldown"], -1)
			record.lootTable, _ = row["LootTable"].(string)
			record.lootSeed, _ = row["LootTableSeed"].(int64)
		case "minecraft:furnace", "minecraft:smoker", "minecraft:blast_furnace":
			record.remaining = nbtNumberOr(row["lit_time_remaining"], 0)
			record.cook = int16(nbtNumberOr(row["cooking_time_spent"], 0))
		default:
			continue
		}
		x, okx := nbtNumber(row["x"])
		y, oky := nbtNumber(row["y"])
		z, okz := nbtNumber(row["z"])
		if !okx || !oky || !okz {
			continue
		}
		p := world.Pos{X: int(x), Y: int(y), Z: int(z)}
		key := [2]int{p.X >> 4, p.Z >> 4}
		state := &d.storageSave
		if state.watching != d.w {
			state.columns.Clear()
			s.watchColumnEdits(d)
			state.watching = d.w
		}
		prior, _ := state.columns.Load(key)
		col, _ := prior.(*savedStorageColumn)
		if col != nil && col.written.ok && col.written != result {
			if saved, ok := col.blocks[p]; ok && saved.kind == kind {
				saved.apply(row)
			}
			continue
		}
		if result == nil {
			continue
		}
		if col == nil || col.written != result {
			col = &savedStorageColumn{written: result, blocks: make(map[world.Pos]savedStorageBlock)}
			state.columns.Store(key, col)
		}
		record.kind = kind
		col.blocks[p] = record
	}
	return rows
}
