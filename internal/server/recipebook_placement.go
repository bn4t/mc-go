package server

import (
	"math"

	"mc-go/internal/data"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// placeStackedRecipe handles maximum placement, repeated placement, and
// single placement in an empty crafting grid. It also handles 776
// placement rejection after checking that the existing grid can be returned.
func (s *Server) placeStackedRecipe(sess *Session, w *openWindow, side int, recipe data.Recipe, shape []data.Ingredient, makeAll bool) bool {
	sess.windowMu.Lock()
	if sess.window != w {
		sess.windowMu.Unlock()
		return true
	}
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

	protocol776 := sess.ver.Protocol == ProtocolVersion
	var requested int32
	var repeating, replaceOccupied bool
	if !makeAll {
		_, currentRecipe, ok := craftResult(originalCraftGrid, &s.maps)
		repeating = ok && currentRecipe == recipe.ID
		if repeating {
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
		} else {
			replaceOccupied = originalGrid != (craftGrid{})
			if replaceOccupied && !protocol776 {
				return false
			}
			requested = 1
		}
	}
	inventory := before
	// The existing grid must fit in storage before placing new ingredients.
	for _, stack := range originalGrid {
		if !returnRecipeStack(&inventory, stack) {
			if w != nil {
				s.sendRecipeTablePlacement(sess, w, tableBefore[:], tableBefore[:], &before, &before, nil)
			}
			return true
		}
	}
	plannedInventory := inventory
	placed, ok := planStackedRecipe(&plannedInventory, shape, requested)
	var ghost *data.Recipe
	var result ItemStack
	if ok {
		if replaceOccupied {
			// A successful ordinary replacement still uses the existing path.
			return false
		}
		inventory = plannedInventory
		var resultGrid craftGrid
		for cell, stack := range placed[:len(shape)] {
			resultGrid[cell/side*3+cell%side] = stack
		}
		var match bool
		result, _, match = craftResult(resultGrid, &s.maps)
		if !match {
			return true
		}
	} else if protocol776 && !repeating {
		// Retain the returned grid stacks and leave all new ingredients in storage.
		ghost = &recipe
	} else {
		if repeating && w != nil {
			// A repeat at the limit still refreshes the current result.
			s.sendRecipeTablePlacement(sess, w, tableBefore[:], tableBefore[:], &before, &before, nil)
		}
		return makeAll || repeating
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
	if w == nil && inventory == before && ghost == nil {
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
	}
	sess.invMu.Unlock()
	sess.windowMu.Unlock()

	if w != nil {
		s.sendRecipeTablePlacement(sess, w, tableBefore[:], table[:], &before, &inventory, ghost)
	} else {
		s.sendPlayerRecipePlacement(sess, &before, &inventory, ghost)
	}
	return true
}

// sendRecipeGhost publishes the 776 recipe preview for the still-active menu.
func (s *Server) sendRecipeGhost(sess *Session, w *openWindow, recipe data.Recipe) bool {
	var display protocol.Buffer
	station, _ := world.ItemID(stationItem(recipe))
	result, _ := world.ItemID(recipe.Result.Item)
	writeGridRecipeDisplay(&display, recipe, station, result)
	return s.sendRecipeGhostDisplay(sess, w, display.Bytes())
}

func (s *Server) sendRecipeGhostDisplay(sess *Session, w *openWindow, display []byte) bool {
	if sess.ver.Protocol != ProtocolVersion || len(display) == 0 {
		return false
	}
	var window int32
	if w != nil {
		window = w.id
	}
	var b protocol.Buffer
	b.VarInt(window)
	b.Raw(display)

	sess.windowMu.Lock()
	defer sess.windowMu.Unlock()
	return sess.window == w && sess.write(IDPlayPlaceGhostRecipe, b.Bytes()) == nil
}

// sendRecipeTablePlacement refreshes the result, sends any ghost display,
// then publishes changed grid and storage slots in menu order. Slot updates
// advance the revision. The ghost display carries no revision.
func (s *Server) sendRecipeTablePlacement(sess *Session, w *openWindow, beforeGrid, afterGrid []ItemStack, beforeInv, afterInv *[slotCount]ItemStack, ghost *data.Recipe) {
	send := func(slot int, stack ItemStack) bool {
		sess.windowMu.Lock()
		if sess.window != w {
			sess.windowMu.Unlock()
			return false
		}
		sess.windowState = (sess.windowState + 1) & 32767
		state := sess.windowState
		sess.windowMu.Unlock()
		return s.sendWindowSlot(sess, w.id, state, int16(slot), stack) == nil
	}
	if !send(craftTableResult, afterGrid[craftTableResult]) || ghost != nil && !s.sendRecipeGhost(sess, w, *ghost) {
		return
	}
	for slot := craftTableGridOff; slot < len(afterGrid); slot++ {
		stack := afterGrid[slot]
		if stack != beforeGrid[slot] && !send(slot, stack) {
			return
		}
	}
	const inventoryOffset = craftTableGridOff + craftTableGrid - slotMainStart
	for slot := slotMainStart; slot < slotOffhand; slot++ {
		if afterInv[slot] != beforeInv[slot] && !send(slot+inventoryOffset, afterInv[slot]) {
			return
		}
	}
}

// sendPlayerRecipePlacement publishes previews while clearing and refilling.
// On insufficient stock the ghost follows the clear previews. Grid and
// storage slot updates then describe the single committed inventory.
func (s *Server) sendPlayerRecipePlacement(sess *Session, before, after *[slotCount]ItemStack, ghost *data.Recipe) {
	send := func(slot int, stack ItemStack) bool {
		state := (sess.invState.Load() + 1) & 32767
		sess.invState.Store(state)
		return s.sendWindowSlot(sess, 0, state, int16(slot), stack) == nil
	}
	cells := [...]int{0, 1, 3, 4}
	var grid craftGrid
	for i, cell := range cells {
		grid[cell] = before[slotCraftStart+i]
	}
	maps := &s.maps
	var result ItemStack
	for i, cell := range cells {
		occupied := !grid[cell].Empty()
		grid[cell] = ItemStack{}
		if i == 0 || occupied {
			result, _, _ = craftResult(grid, maps)
		}
		if !send(slotCraftResult, result) {
			return
		}
	}
	if ghost != nil && !s.sendRecipeGhost(sess, nil, *ghost) {
		return
	}
	for i, cell := range cells {
		stack := after[slotCraftStart+i]
		if stack.Empty() {
			continue
		}
		grid[cell] = stack
		result, _, _ = craftResult(grid, maps)
		if !send(slotCraftResult, result) {
			return
		}
	}
	for i := range cells {
		slot := slotCraftStart + i
		if before[slot] != after[slot] && !send(slot, after[slot]) {
			return
		}
	}
	for slot := slotMainStart; slot < slotOffhand; slot++ {
		if before[slot] != after[slot] && !send(slot, after[slot]) {
			return
		}
	}
}

type recipePlacementSupply struct {
	stack ItemStack
	name  string
	count int64
	slots []*ItemStack
}

// planStackedRecipe plans a uniform ingredient count across occupied cells.
// Zero requested means the largest possible count. Armor and offhand are
// unavailable.
func planStackedRecipe(inventory *[slotCount]ItemStack, shape []data.Ingredient, requested int32) (craftGrid, bool) {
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

func returnRecipeStack(inventory *[slotCount]ItemStack, moving ItemStack) bool {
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
