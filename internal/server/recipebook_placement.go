package server

import (
	"math"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

// placeStackedRecipe handles maximum placement and repeated placement of the
// current recipe. A new ordinary recipe uses the single-placement path.
func (s *Server) placeStackedRecipe(sess *Session, w *openWindow, side int, recipeID string, shape []data.Ingredient, makeAll bool) bool {
	sess.windowMu.Lock()
	sess.invMu.RLock()
	before := sess.inv
	var tableBefore [craftTableGridOff + craftTableGrid]ItemStack
	if w != nil {
		tableBefore = w.craft.slots
	}
	sess.invMu.RUnlock()
	sess.windowMu.Unlock()

	var originalGrid, originalCraftGrid craftGrid
	for cell := range shape {
		slot := gridSlot(w, side, cell)
		if w != nil {
			originalGrid[cell] = tableBefore[slot]
		} else {
			originalGrid[cell] = before[slot]
		}
		originalCraftGrid[cell/side*3+cell%side] = originalGrid[cell]
	}

	var requested int32
	if !makeAll {
		_, currentRecipe, ok := craftResult(originalCraftGrid, &sess.dimension().maps)
		if !ok || currentRecipe != recipeID {
			return false
		}
		smallest := int32(math.MaxInt32)
		for _, stack := range originalGrid {
			if !stack.Empty() {
				smallest = min(smallest, stack.Count)
			}
		}
		if smallest == math.MaxInt32 {
			return true
		}
		requested = smallest + 1
	}
	inventory := before
	placed, ok := planStackedRecipe(&inventory, originalGrid, shape, requested)
	if !ok {
		return true
	}

	var resultGrid craftGrid
	for cell := range shape {
		resultGrid[cell/side*3+cell%side] = placed[cell]
	}
	result, _, ok := craftResult(resultGrid, &sess.dimension().maps)
	if !ok {
		return true
	}
	table := tableBefore
	if w != nil {
		copy(table[craftTableGridOff:], placed[:])
		table[craftTableResult] = result
	} else {
		for cell := range shape {
			inventory[gridSlot(w, side, cell)] = placed[cell]
		}
		inventory[slotCraftResult] = result
	}
	if inventory == before && table == tableBefore {
		return true
	}

	sess.windowMu.Lock()
	sess.invMu.Lock()
	if sess.window != w || sess.inv != before || w != nil && w.craft.slots != tableBefore {
		sess.invMu.Unlock()
		sess.windowMu.Unlock()
		return true
	}
	sess.inv = inventory
	if w != nil {
		w.craft.slots = table
		sess.windowState = (sess.windowState + 1) & 32767
	} else {
		sess.invState.Store((sess.invState.Load() + 1) & 32767)
	}
	sess.invMu.Unlock()
	sess.windowMu.Unlock()

	if w != nil {
		s.sendCraftTableContent(sess, w.craft)
	} else {
		_ = s.sendContainerContent(sess)
	}
	return true
}

type recipePlacementSupply struct {
	stack ItemStack
	name  string
	count int64
	slots []*ItemStack
}

// planStackedRecipe plans a uniform ingredient count across occupied cells.
// Zero requested means the largest possible count. Armor and offhand are
// unavailable, and remaining grid items must fit before a plan can commit.
func planStackedRecipe(inventory *[slotCount]ItemStack, remainingGrid craftGrid, shape []data.Ingredient, requested int32) (craftGrid, bool) {
	var supplies []recipePlacementSupply
	add := func(slot *ItemStack) {
		if slot.Empty() {
			return
		}
		for i := range supplies {
			supply := &supplies[i]
			if supply.stack.Stackable(*slot) {
				supply.count += int64(slot.Count)
				supply.slots = append(supply.slots, slot)
				return
			}
		}
		if name, ok := world.ItemName(slot.ID); ok {
			supplies = append(supplies, recipePlacementSupply{
				stack: *slot, name: name, count: int64(slot.Count), slots: []*ItemStack{slot},
			})
		}
	}
	// Draw existing grid ingredients first to minimize displaced stacks.
	for cell := range shape {
		add(&remainingGrid[cell])
	}
	for slot := slotMainStart; slot < slotOffhand; slot++ {
		add(&inventory[slot])
	}

	var choices [craftTableGrid][]int
	var upper int32
	for cell, ingredient := range shape {
		if len(ingredient.Items) == 0 {
			continue
		}
		for group, supply := range supplies {
			if ingredient.Accepts(supply.name) {
				choices[cell] = append(choices[cell], group)
				upper = max(upper, maxStackOfID(supply.stack.ID))
			}
		}
		if len(choices[cell]) == 0 {
			return craftGrid{}, false
		}
	}
	var matched [craftTableGrid]int
	var count int32
	low, high := int32(1), upper
	if requested > 0 {
		low, high = requested, min(requested, upper)
	}
	// Feasibility decreases with the count requested in every cell.
	for low <= high {
		n := low + (high-low)/2
		match, ok := matchRecipePlacement(choices, supplies, n)
		if ok {
			count, matched = n, match
			low = n + 1
		} else {
			high = n - 1
		}
	}
	if count == 0 {
		return craftGrid{}, false
	}

	var grid craftGrid
	for cell, group := range matched {
		if group < 0 {
			continue
		}
		supply := supplies[group]
		grid[cell] = supply.stack.withCount(count)
		needed := count
		for _, slot := range supply.slots {
			take := min(needed, slot.Count)
			slot.Count -= take
			if slot.Count == 0 {
				*slot = ItemStack{}
			}
			needed -= take
			if needed == 0 {
				break
			}
		}
		if needed != 0 {
			return craftGrid{}, false
		}
	}

	for _, stack := range remainingGrid {
		if !returnShiftRecipeStack(inventory, stack) {
			return craftGrid{}, false
		}
	}
	return grid, true
}

// matchRecipePlacement assigns whole cells to component-compatible supplies.
// A full supply can redirect one of its current cells to another accepted
// material, so a flexible ingredient cannot starve a constrained ingredient.
func matchRecipePlacement(choices [craftTableGrid][]int, supplies []recipePlacementSupply, count int32) ([craftTableGrid]int, bool) {
	var matched [craftTableGrid]int
	for cell := range matched {
		matched[cell] = -1
	}
	room := make([]int, len(supplies))
	for group, supply := range supplies {
		if count <= maxStackOfID(supply.stack.ID) {
			room[group] = int(min(int64(craftTableGrid), supply.count/int64(count)))
		}
	}
	visited := make([]bool, len(supplies))
	var assign func(int) bool
	assign = func(cell int) bool {
		// Keep earlier cells' choices while this cell has a free material.
		for _, group := range choices[cell] {
			if !visited[group] && room[group] > 0 {
				room[group]--
				matched[cell] = group
				return true
			}
		}
		for _, group := range choices[cell] {
			if visited[group] {
				continue
			}
			visited[group] = true
			for other, current := range matched {
				if current == group && assign(other) {
					matched[cell] = group
					return true
				}
			}
		}
		return false
	}
	for cell, groups := range choices {
		if len(groups) == 0 {
			continue
		}
		clear(visited)
		if !assign(cell) {
			return matched, false
		}
	}
	return matched, true
}

func returnShiftRecipeStack(inventory *[slotCount]ItemStack, moving ItemStack) bool {
	if moving.Empty() {
		return true
	}
	// Merge first, then use empty storage slots in hotbar/main order.
	storage := [2][]ItemStack{inventory[slotHotbarStart:slotOffhand], inventory[slotMainStart:slotHotbarStart]}
	for _, slots := range storage {
		for i := range slots {
			if !slots[i].Empty() {
				insertStack(&slots[i], &moving)
				if moving.Empty() {
					return true
				}
			}
		}
	}
	for _, slots := range storage {
		for i := range slots {
			if !slots[i].Empty() {
				continue
			}
			n := min(maxStackOfID(moving.ID), moving.Count)
			slots[i] = moving.withCount(n)
			moving.Count -= n
			if moving.Empty() {
				return true
			}
		}
	}
	return false
}
