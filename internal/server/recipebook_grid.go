package server

import (
	"math"

	"mc-go/internal/data"
)

// The player book tests the complete pattern even if it is larger than
// 2x2. When placing it, only the first cells that fit are consumed.
// Narrow shaped patterns on the table start in the middle column, and
// short ones in the middle row. Shapeless entries start at the top left.
func bookGridItems(recipe data.Recipe, side int, ids [craftTableGrid]int32) [craftTableGrid]int32 {
	if recipe.Type != data.CraftingShaped {
		return ids
	}
	rows := trimPattern(recipe.Pattern)
	if len(rows) == 0 {
		return [craftTableGrid]int32{}
	}
	width := len(rows[0])
	dx, dy := max(0, (side-width)/2), max(0, (side-len(rows))/2)
	var out [craftTableGrid]int32
	next := 0
	for y := dy; y < side; y++ {
		for x := dx; x < min(side, dx+width) && next < width*len(rows); x++ {
			out[y*side+x] = ids[next]
			next++
		}
	}
	return out
}

func isGridRecipe(recipe data.Recipe) bool {
	switch recipe.Type {
	case data.CraftingShaped, data.CraftingShapeless, data.CraftingDye, data.CraftingImbue, data.CraftingTransmute:
		return true
	}
	return false
}

// The room check admits any existing merge target. For the remaining
// items, count whole stacks of each type that need a vacant storage slot.
// Returning them below still enforces component equality and real limits.
func (sess *Session) roomForBookGridLocked(inputs []ItemStack) bool {
	if sess.mode() == GameModeCreative {
		return true
	}
	free := 0
	for _, it := range sess.inv[slotMainStart:slotOffhand] {
		if it.Empty() {
			free++
		}
	}
	var needed []ItemStack
next:
	for _, it := range inputs {
		if it.Empty() {
			continue
		}
		for _, stored := range sess.inv[slotMainStart : slotOffhand+1] {
			if stored.Stackable(it) && stored.Count < stored.stackLimit() {
				continue next
			}
		}
		for i, group := range needed {
			if group.ID == it.ID && group.Count+it.Count <= group.stackLimit() {
				needed[i].Count += it.Count
				continue next
			}
		}
		if len(needed) >= free {
			return false
		}
		needed = append(needed, it)
	}
	return true
}

// Repeating a matching recipe adds one to the smallest stack. A full
// occupied cell stops even a maximum request from redistributing stock.
func bookGridAmount(inputs []ItemStack, maximum int32, repeating, all bool) int32 {
	n := int32(1)
	if repeating {
		smallest := int32(math.MaxInt32)
		for _, it := range inputs {
			if it.Empty() {
				continue
			}
			if it.Count >= min(maximum, it.stackLimit()) {
				return 0
			}
			smallest = min(smallest, it.Count)
		}
		if smallest == math.MaxInt32 {
			return 0
		}
		n = smallest + 1
	}
	if all {
		return maximum
	}
	return n
}

type gridBookEdit struct {
	refresh, preview bool
	results          []ItemStack
	drops            []ItemStack
}

func (s *Server) editBookGrid(sess *Session, w *openWindow, recipe data.Recipe, all bool) gridBookEdit {
	sess.windowMu.Lock()
	defer sess.windowMu.Unlock()
	if sess.window != w {
		return gridBookEdit{}
	}
	sess.invMu.Lock()
	defer sess.invMu.Unlock()
	side := 2
	slots := sess.inv[slotCraftResult:slotArmorStart]
	if w != nil {
		side = 3
		slots = w.craft.slots[:]
	}
	inputs := slots[1:]
	gridRecipe := isGridRecipe(recipe)
	// The table always refreshes its result for a crafting display,
	// including rejected repeats and attempts with no room to clear.
	edit := gridBookEdit{refresh: w != nil && gridRecipe}
	if !sess.roomForBookGridLocked(inputs) {
		return edit
	}
	plan := countRecipeStock(&sess.inv, inputs).plan(recipe)
	quantity := plan.maximum()
	var ids [craftTableGrid]int32
	if quantity > 0 {
		if !gridRecipe {
			return edit
		}
		var current craftGrid
		for i, it := range inputs {
			current[i/side*3+i%side] = it
		}
		_, id, ok := craftResult(current, &s.maps)
		want := bookGridAmount(inputs, quantity, ok && id == recipe.ID, all)
		ids, quantity = plan.inputs(want)
		if quantity == 0 {
			return edit
		}
		ids = bookGridItems(recipe, side, ids)
	} else {
		edit.preview = w == nil || gridRecipe
	}

	original := sess.inv
	old := append([]ItemStack(nil), slots...)
	for i, it := range inputs {
		rest, _ := sess.mergePickupStackLocked(it)
		if !rest.Empty() {
			if edit.drops == nil {
				edit.drops = make([]ItemStack, len(inputs))
			}
			edit.drops[i] = rest
		}
	}
	var grid craftGrid
	for i := range inputs {
		inputs[i] = ItemStack{}
		if ids[i] != 0 {
			inputs[i] = pullRecipeIngredient(&sess.inv, ids[i], quantity)
			grid[i/side*3+i%side] = inputs[i]
		}
	}
	slots[0], _, _ = craftResult(grid, &s.maps)

	// Result previews are immediate. Other slots show only the net
	// change when the server broadcasts this player's current menu.
	if w == nil {
		edit.results = s.recipePreviews(old[1:], inputs, edit.drops)
		// A partial return leaves its remainder visible during the clear.
		// Once the ghost appears, publish the actual cleared result too.
		original[slotCraftResult] = edit.results[len(edit.results)-1]
		sess.queueBookInventoryLocked(&original)
	} else {
		pending := w.pendingMenuEdits()
		for i, it := range old {
			if i == 0 && edit.refresh {
				delete(pending.slots, i)
				continue
			}
			if !menuRemoteStackEqual(it, slots[i]) {
				pending.remember(i, it)
			}
		}
		for slot := slotMainStart; slot < slotOffhand; slot++ {
			if !menuRemoteStackEqual(original[slot], sess.inv[slot]) {
				pending.remember(slot-slotMainStart+len(slots), original[slot])
			}
		}
		if !menuRemoteStackEqual(original[slotOffhand], sess.inv[slotOffhand]) {
			w.rememberHiddenSlot(slotOffhand, original[slotOffhand])
		}
	}
	return edit
}

func (sess *Session) queueBookInventoryLocked(before *[slotCount]ItemStack) {
	var changed uint64
	// The last preview supersedes any earlier result in the same frame.
	if _, pending := sess.pendingRecipeSlots[slotCraftResult]; pending {
		sess.pendingRecipeSlots[slotCraftResult] = before[slotCraftResult]
	}
	for slot := int16(slotCraftResult); slot < slotCount; slot++ {
		if menuRemoteStackEqual(before[slot], sess.inv[slot]) {
			continue
		}
		if sess.pendingRecipeSlots == nil {
			sess.pendingRecipeSlots = make(map[int16]ItemStack)
		}
		if _, exists := sess.pendingRecipeSlots[slot]; !exists {
			sess.pendingRecipeSlots[slot] = before[slot]
		}
		changed |= 1 << slot
	}
	if changed != 0 {
		sess.pendingInventoryChanges.Or(changed)
	}
}

func (s *Server) placeBookGrid(sess *Session, w *openWindow, index int, display int32, all bool) {
	if index < 0 || index >= len(data.Recipes) {
		return
	}
	edit := s.editBookGrid(sess, w, data.Recipes[index], all)
	if w == nil {
		// The player grid returns overflow one cell at a time.
		// Each dropped stack reaches the client just before that cell's preview.
		for i, result := range edit.results {
			if i < len(edit.drops) && !edit.drops[i].Empty() {
				s.tossMenuRemainder(sess, edit.drops[i])
			}
			s.publishCommandResult(sess, result)
		}
	} else {
		for _, rest := range edit.drops {
			if !rest.Empty() {
				s.tossMenuRemainder(sess, rest)
			}
		}
		if edit.refresh {
			s.sendContainerMenuSlots(sess, w, []int{craftTableResult})
		}
	}
	if edit.preview {
		if profile, err := sess.javaProfile(); err == nil {
			s.sendRecipeGhostDisplay(sess, w, profile.ghostRecipeDisplay(index, display))
		}
	}
}
