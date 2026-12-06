package server

import (
	"mc-go/internal/data"
	"mc-go/internal/world"
)

// Recipe book state uses canonical data.Recipes indexes. The Java profile
// translates incoming display IDs before calling this internal API; display
// IDs differ by protocol and can expand one recipe into several entries.

// recipeByID resolves a canonical recipe index, reporting false when the index
// is outside the table or not a grid-craftable recipe.
func recipeByID(id int32) (data.Recipe, bool) {
	if id < 0 || int(id) >= len(data.Recipes) {
		return data.Recipe{}, false
	}
	r := data.Recipes[id]
	if r.Type != data.CraftingShaped && r.Type != data.CraftingShapeless {
		return data.Recipe{}, false
	}
	return r, true
}

// placeRecipe places a single set of ingredients or clears the grid and
// requests a ghost preview when the recipe cannot be made.
func (s *Server) placeRecipe(sess *Session, windowID int32, recipeID int, makeAll bool) bool {
	sess.recipesMu.Lock()
	known := sess.unlockedRecipes[recipeID]
	sess.recipesMu.Unlock()
	if !known || sess.mode() == GameModeSpectator {
		return false
	}
	rec, ok := recipeByID(int32(recipeID))
	if !ok {
		return false
	}

	sess.windowMu.Lock()
	w := sess.window
	side := 2
	if w == nil {
		if windowID != 0 {
			sess.windowMu.Unlock()
			return false
		}
	} else {
		if w.id != windowID || w.craft == nil {
			sess.windowMu.Unlock()
			return false
		}
		side = 3
	}
	shape, ok := recipeShape(rec, side)
	if !ok {
		sess.windowMu.Unlock()
		return false
	}

	sess.invMu.Lock()
	inv := sess.inv
	grid := inv[slotCraftStart : slotCraftStart+side*side]
	var table [10]ItemStack
	if w != nil {
		table = w.craft.slots
		grid = table[craftTableGridOff:]
	}
	var leftovers []ItemStack
	for i, stack := range grid {
		if rest := returnRecipeInput(&inv, invSlotForHotbar(sess.held.Load()), stack); !rest.Empty() {
			leftovers = append(leftovers, rest)
		}
		grid[i] = ItemStack{}
	}
	if len(leftovers) != 0 && sess.mode() != GameModeCreative {
		sess.invMu.Unlock()
		sess.windowMu.Unlock()
		return false
	}
	// A successful shift-click still places one serving.
	_ = makeAll
	placed := fillRecipeGrid(&inv, grid, shape)
	inventoryChanged := inv != sess.inv
	sess.inv = inv
	if w != nil {
		inventoryChanged = inventoryChanged || table != w.craft.slots
		w.craft.slots = table
	}
	sess.invMu.Unlock()
	sess.windowMu.Unlock()

	for _, stack := range leftovers {
		s.dropMenuItem(sess, stack)
	}
	if inventoryChanged {
		if w != nil {
			s.refreshTableResult(sess, w.craft)
			s.sendCraftTableContent(sess, w.craft)
		} else {
			s.refreshCraftResult(sess)
			_ = s.sendContainerContent(sess)
		}
	}
	return !placed
}

// returnRecipeInput fits a returned input into a detached inventory,
// using the same merge priority as a closing menu.
func returnRecipeInput(inv *[slotCount]ItemStack, held int16, stack ItemStack) ItemStack {
	if stack.Empty() {
		return ItemStack{}
	}
	merge := func(slot int16) {
		dst := &inv[slot]
		if dst.Stackable(stack) {
			n := min(stack.Count, maxStackOfID(dst.ID)-dst.Count)
			if n > 0 {
				dst.Count += n
				stack.Count -= n
			}
		}
	}
	merge(held)
	merge(slotOffhand)
	for slot := int16(slotHotbarStart); slot < slotOffhand; slot++ {
		merge(slot)
	}
	for slot := int16(slotMainStart); slot < slotHotbarStart; slot++ {
		merge(slot)
	}
	for _, slots := range [][2]int16{{slotHotbarStart, slotOffhand}, {slotMainStart, slotHotbarStart}} {
		for slot := slots[0]; slot < slots[1] && !stack.Empty(); slot++ {
			if inv[slot].Empty() {
				n := min(stack.Count, maxStackOfID(stack.ID))
				inv[slot] = stack.withCount(n)
				stack.Count -= n
			}
		}
	}
	return stack
}

// fillRecipeGrid matches each ingredient to a distinct available inventory
// unit. A later ingredient can claim a previously matched unit if the
// previous ingredient can use an alternative. No stacks move on failure.
func fillRecipeGrid(inv *[slotCount]ItemStack, grid []ItemStack, shape []data.Ingredient) bool {
	allowed := make([]map[int32]bool, len(shape))
	for i, ingredient := range shape {
		if len(ingredient.Items) == 0 {
			continue
		}
		allowed[i] = make(map[int32]bool, len(ingredient.Items))
		for _, item := range ingredient.Items {
			if id, ok := world.ItemID(item); ok {
				allowed[i][id] = true
			}
		}
	}
	var units []int16
	for slot := int16(slotMainStart); slot < slotOffhand; slot++ {
		stack := inv[slot]
		if !stack.Empty() && stack.Damage == 0 && stack.Name == "" && stack.Ench == "" {
			for range min(int(stack.Count), len(shape)) {
				units = append(units, slot)
			}
		}
	}
	owner := make([]int, len(units))
	for i := range owner {
		owner[i] = -1
	}
	var assign func(int, []bool) bool
	assign = func(cell int, visited []bool) bool {
		for i, slot := range units {
			if visited[i] || !allowed[cell][inv[slot].ID] {
				continue
			}
			visited[i] = true
			if owner[i] < 0 || assign(owner[i], visited) {
				owner[i] = cell
				return true
			}
		}
		return false
	}
	for cell, options := range allowed {
		if options != nil && !assign(cell, make([]bool, len(units))) {
			return false
		}
	}
	for i, cell := range owner {
		if cell < 0 {
			continue
		}
		slot := units[i]
		grid[cell] = inv[slot].withCount(1)
		inv[slot].Count--
		if inv[slot].Empty() {
			inv[slot] = ItemStack{}
		}
	}
	return true
}

// recipeShape normalises a recipe into a side x side ingredient matrix
// (row-major), reporting false when the recipe cannot fit.
func recipeShape(rec data.Recipe, side int) ([]data.Ingredient, bool) {
	grid := make([]data.Ingredient, side*side)
	if rec.Type == data.CraftingShapeless {
		// Shapeless: place the ingredients in the first cells.
		if len(rec.Ingredients) > side*side {
			return nil, false
		}
		copy(grid, rec.Ingredients)
		return grid, true
	}
	rows := trimPattern(rec.Pattern)
	if len(rows) == 0 || len(rows) > side {
		return nil, false
	}
	width := 0
	for _, r := range rows {
		if len(r) > width {
			width = len(r)
		}
	}
	if width > side {
		return nil, false
	}
	for y, row := range rows {
		for x := 0; x < len(row); x++ {
			if row[x] == ' ' {
				continue
			}
			in, ok := rec.Key[row[x]]
			if !ok {
				return nil, false
			}
			grid[y*side+x] = in
		}
	}
	return grid, true
}
