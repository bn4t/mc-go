package server

import (
	"mc-go/internal/data"
	"mc-go/internal/world"
)

func furnaceRecipeStock(inventory *[slotCount]ItemStack, f *furnaceData) recipeStock {
	return countRecipeStock(inventory, f.slots[:])
}

// Pick the input type and quantity before returning the old contents.
// Repeats consider the current stack's limit. The maximum request uses
// the item's default limit and can draw from more than one stack.
func (stock recipeStock) furnaceRequest(recipe data.Recipe, input ItemStack, all bool) (id, count int32, apply bool) {
	if !recipe.IsCooking() {
		return 0, 0, !stock.fitsGrid(recipe)
	}
	if len(recipe.Ingredients) != 1 {
		return 0, 0, false
	}
	ingredient := recipe.Ingredients[0]
	var upper int32
	for _, name := range ingredient.Items {
		if item, ok := world.ItemID(name); ok {
			upper = max(upper, stock[item])
		}
	}
	if upper == 0 {
		return 0, 0, true
	}
	count = 1
	if !input.Empty() {
		name, _ := world.ItemName(input.ID)
		if ingredient.Accepts(name) {
			if input.Count >= min(input.stackLimit(), upper) {
				return 0, 0, false
			}
			count = input.Count + 1
		}
	}
	if all {
		count = upper
	}
	// Several ingredients can supply this quantity. Live 26.2 servers
	// vary on ties, so keep a stable registry order among valid choices.
	for _, name := range ingredient.Items {
		if item, ok := world.ItemID(name); ok && stock[item] >= count && (id == 0 || item < id) {
			id = item
		}
	}
	if id == 0 {
		return 0, 0, false
	}
	return id, min(count, maxStackOfID(id)), true
}

func (sess *Session) roomForFurnaceInputLocked(input ItemStack) bool {
	if input.Empty() || sess.mode() == GameModeCreative || sess.firstEmptySlotLocked() >= 0 {
		return true
	}
	for _, it := range sess.inv[slotMainStart : slotOffhand+1] {
		if it.Stackable(input) && it.Count < it.stackLimit() {
			return true
		}
	}
	return false
}

type furnaceBookEdit struct {
	previous              map[int]ItemStack
	drops                 []ItemStack
	preview, blockChanged bool
	spent, total          int32
}

func (sess *Session) editFurnaceRecipe(w *openWindow, recipe data.Recipe, all bool) (furnaceBookEdit, bool) {
	sess.windowMu.Lock()
	defer sess.windowMu.Unlock()
	if sess.window != w {
		return furnaceBookEdit{}, false
	}
	sess.invMu.Lock()
	defer sess.invMu.Unlock()
	d, f := w.dim, w.furnace
	d.furnaces.mu.Lock()
	defer d.furnaces.mu.Unlock()
	if d.furnaces.furnaces[w.pos] != f || !sess.roomForFurnaceInputLocked(f.slots[furnaceInput]) {
		return furnaceBookEdit{}, false
	}
	stock := furnaceRecipeStock(&sess.inv, f)
	id, count, ok := stock.furnaceRequest(recipe, f.slots[furnaceInput], all)
	if !ok {
		return furnaceBookEdit{}, false
	}
	edit := furnaceBookEdit{previous: make(map[int]ItemStack), preview: count == 0, spent: f.cook, total: f.cookTotal}
	before := f.slots
	old := sess.inv
	for _, slot := range []int{furnaceInput, furnaceOutput} {
		remainder, _ := sess.mergePickupStackLocked(f.slots[slot])
		if !remainder.Empty() {
			edit.drops = append(edit.drops, remainder)
		}
		f.slots[slot] = ItemStack{}
	}
	if count > 0 {
		f.slots[furnaceInput] = pullRecipeIngredient(&sess.inv, id, count)
	}
	f.cook = 0
	f.refreshCookTotal()
	for i, it := range f.slots {
		if !menuRemoteStackEqual(it, before[i]) {
			edit.previous[i] = before[i]
			edit.blockChanged = true
		}
	}
	for slot := slotMainStart; slot < slotOffhand; slot++ {
		if !menuRemoteStackEqual(old[slot], sess.inv[slot]) {
			edit.previous[slot-slotMainStart+furnaceSlots] = old[slot]
		}
	}
	if !menuRemoteStackEqual(old[slotOffhand], sess.inv[slotOffhand]) {
		w.rememberHiddenSlot(slotOffhand, old[slotOffhand])
	}
	return edit, true
}

func (s *Server) placeFurnaceRecipe(sess *Session, w *openWindow, index int, display int32, all bool) {
	if index < 0 || index >= len(data.Recipes) {
		return
	}
	edit, ok := sess.editFurnaceRecipe(w, data.Recipes[index], all)
	if !ok {
		return
	}
	for _, stack := range edit.drops {
		s.tossMenuRemainder(sess, stack)
	}
	if edit.preview {
		if profile, err := sess.javaProfile(); err == nil {
			s.sendRecipeGhostDisplay(sess, w, profile.ghostRecipeDisplay(index, display))
		}
	}
	// The preview is immediate. Slot deltas and cooking indicators
	// are sampled on each viewer's player tick, even in a frozen world.
	s.sessions.Range(func(_, value any) bool {
		viewer := value.(*Session)
		viewer.windowMu.Lock()
		defer viewer.windowMu.Unlock()
		menu := viewer.window
		if menu == nil || menu.furnace != w.furnace {
			return true
		}
		pending := menu.pendingMenuEdits()
		for slot, old := range edit.previous {
			if slot < furnaceSlots || menu == w {
				pending.remember(slot, old)
			}
		}
		if !pending.hasFurnaceCook {
			pending.hasFurnaceCook = true
			pending.furnaceCook = edit.spent
		}
		if !pending.hasFurnaceCookTotal {
			pending.hasFurnaceCookTotal = true
			pending.furnaceCookTotal = edit.total
		}
		return true
	})
	if edit.blockChanged {
		s.rsContainerChanged(w.dim, w.pos)
	}
}
