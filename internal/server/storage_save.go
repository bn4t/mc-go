package server

import (
	"sync"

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
	clocks  map[world.Pos]storageClock
}

// Only the simulation owner publishes a successful capture. A mutation
// during the write removes its column immediately. Finishing the old
// write cannot put that column back.
type storageSaveResult struct{ ok bool }

type storageClock struct {
	kind      string
	remaining int32
	cook      int16
}

func (d *dimension) storageChanged(p world.Pos) {
	d.storageSave.columns.Delete([2]int{p.X >> 4, p.Z >> 4})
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

// Apply the last written timers to the detached region rows only.
// Leave menu data, /data queries and all runtime counters untouched.
// A nil result is a read-only snapshot with no write to acknowledge.
func (s *Server) storageSaveRows(d *dimension, rows []map[string]any, result *storageSaveResult) []map[string]any {
	for _, row := range rows {
		kind, _ := row["id"].(string)
		var clock storageClock
		switch kind {
		case "minecraft:hopper":
			clock.remaining = nbtNumberOr(row["TransferCooldown"], -1)
		case "minecraft:furnace", "minecraft:smoker", "minecraft:blast_furnace":
			clock.remaining = nbtNumberOr(row["lit_time_remaining"], 0)
			clock.cook = int16(nbtNumberOr(row["cooking_time_spent"], 0))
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
			if saved, ok := col.clocks[p]; ok && saved.kind == kind {
				if kind == "minecraft:hopper" {
					row["TransferCooldown"] = saved.remaining
				} else {
					row["lit_time_remaining"] = int16(saved.remaining)
					row["cooking_time_spent"] = saved.cook
				}
			}
			continue
		}
		if result == nil {
			continue
		}
		if col == nil || col.written != result {
			col = &savedStorageColumn{written: result, clocks: make(map[world.Pos]storageClock)}
			state.columns.Store(key, col)
		}
		clock.kind = kind
		col.clocks[p] = clock
	}
	return rows
}
