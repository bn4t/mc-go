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

// placeRecipe fills the active crafting grid from a recipe-book click.
// Shift-click places as many complete sets of ingredients as possible.
func (s *Server) placeRecipe(sess *Session, windowID, recipeID, displayID int32, makeAll bool) {
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	side := 2
	if w != nil {
		if w.id != windowID || sess.ver.Protocol == ProtocolVersion && !blockMenuStillValid(sess, w) {
			return
		}
		if w.furnace != nil && sess.ver.Protocol == ProtocolVersion {
			s.placeFurnaceRecipe(sess, w, int(recipeID), displayID, makeAll)
			return
		}
		if w.craft == nil {
			return
		}
		side = 3
	} else if windowID != 0 && (makeAll || sess.ver.Protocol == ProtocolVersion) {
		return
	}
	if sess.ver.Protocol == ProtocolVersion {
		s.placeBookGrid(sess, w, int(recipeID), displayID, makeAll)
		return
	}
	rec, ok := recipeByID(recipeID)
	if !ok {
		return
	}
	shape, ok := recipeShape(rec, side)
	if !ok {
		return
	}
	if s.placeStackedRecipe(sess, w, side, rec, shape, makeAll) {
		return
	}
	s.clearGrid(sess, w, side)
	s.fillGrid(sess, w, side, shape)
	s.syncCraftGrid(sess, w, side)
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

// gridSlot maps a (row, col) grid cell to its menu slot.
func gridSlot(w *openWindow, side, cell int) int16 {
	if w != nil && w.craft != nil {
		return int16(craftTableGridOff + cell)
	}
	// The player inventory grid is 2x2 at menu slots 1-4.
	row, col := cell/side, cell%side
	return int16(slotCraftStart + row*2 + col)
}

// clearGrid returns every grid stack to the inventory.
func (s *Server) clearGrid(sess *Session, w *openWindow, side int) {
	for cell := 0; cell < side*side; cell++ {
		slot := gridSlot(w, side, cell)
		it := s.gridStack(sess, w, slot)
		if it.Empty() {
			continue
		}
		s.setGridStack(sess, w, slot, ItemStack{})
		sess.addStack(it)
	}
}

// fillGrid draws one of each required ingredient from the inventory
// into its grid cell, trying the ingredient's acceptable items in
// order and taking the first the player has. Ingredients the inventory
// cannot supply leave the cell empty in this fallback.
func (s *Server) fillGrid(sess *Session, w *openWindow, side int, shape []data.Ingredient) {
	for cell, want := range shape {
		if len(want.Items) == 0 {
			continue
		}
		for _, name := range want.Items {
			itemID, ok := world.ItemID(name)
			if !ok {
				continue
			}
			if !sess.takeOneFromInventory(itemID) {
				continue
			}
			s.setGridStack(sess, w, gridSlot(w, side, cell), ItemStack{ID: itemID, Count: 1})
			break
		}
	}
}

// gridStack reads one crafting-grid slot for the open menu.
func (s *Server) gridStack(sess *Session, w *openWindow, slot int16) ItemStack {
	if w != nil && w.craft != nil {
		sess.windowMu.Lock()
		it := w.craft.slots[slot]
		sess.windowMu.Unlock()
		return it
	}
	return sess.stackAt(slot)
}

// setGridStack writes one crafting-grid slot for the open menu.
func (s *Server) setGridStack(sess *Session, w *openWindow, slot int16, it ItemStack) {
	if w != nil && w.craft != nil {
		sess.windowMu.Lock()
		w.craft.slots[slot] = it
		sess.windowMu.Unlock()
		return
	}
	sess.setStack(slot, it)
}

// syncCraftGrid sends a complete menu snapshot after a placement.
func (s *Server) syncCraftGrid(sess *Session, w *openWindow, side int) {
	if w != nil && w.craft != nil {
		s.refreshTableResult(sess, w.craft)
		s.sendCraftTableContent(sess, w.craft)
		return
	}
	_ = side
	s.refreshCraftResult(sess)
	_ = s.sendContainerContent(sess)
}

// takeOneFromInventory removes a single item of the given id from the
// player's main inventory or hotbar, reporting whether one was found.
func (sess *Session) takeOneFromInventory(itemID int32) bool {
	sess.invMu.Lock()
	defer sess.invMu.Unlock()
	for slot := int16(slotMainStart); slot < slotCount; slot++ {
		if slot == slotOffhand {
			continue
		}
		it := sess.inv[slot]
		if it.ID != itemID || it.Empty() {
			continue
		}
		it.Count--
		if it.Count <= 0 {
			sess.inv[slot] = ItemStack{}
		} else {
			sess.inv[slot] = it
		}
		return true
	}
	return false
}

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
