package server

import (
	"slices"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

// A display can count items it cannot actually move. In particular
// the fuel slot is counted but never cleared. The player inventory
// excludes named, enchanted and damaged items before counting.
func usableRecipeStack(it ItemStack) bool {
	if it.Empty() || it.Name != "" || it.Ench != "" {
		return false
	}
	_, wears := it.wearLimit()
	return !wears || it.Damage <= 0
}

type recipeStock map[int32]int32

func countRecipeStock(inventory *[slotCount]ItemStack, slots []ItemStack) recipeStock {
	stock := make(recipeStock)
	for _, it := range inventory[slotMainStart:slotOffhand] {
		if usableRecipeStack(it) {
			stock[it.ID] += min(it.Count, it.stackLimit())
		}
	}
	for _, it := range slots {
		if !it.Empty() {
			stock[it.ID] += min(it.Count, it.stackLimit())
		}
	}
	return stock
}

// Keep holes in shaped patterns. Even the small inventory grid tests
// the full recipe before deciding which cells to fill.
func bookRecipeInputs(recipe data.Recipe) []data.Ingredient {
	switch recipe.Type {
	case data.CraftingShaped:
		var cells []data.Ingredient
		for _, row := range trimPattern(recipe.Pattern) {
			for i := range len(row) {
				cells = append(cells, recipe.Key[row[i]])
			}
		}
		return cells
	case data.CraftingTransmute, data.CraftingDye:
		// All map-cloning previews need the full material count even when
		// their display contains fewer blank maps.
		inputs := []data.Ingredient{recipe.Input}
		for range max(1, recipe.MaterialMax) {
			inputs = append(inputs, recipe.Material)
		}
		return inputs
	case data.CraftingImbue:
		shape := make([]data.Ingredient, craftTableGrid)
		for i := range shape {
			shape[i] = recipe.Material
		}
		shape[4] = recipe.Input
		return shape
	case data.SmithingTrim, data.SmithingTransform:
		return []data.Ingredient{recipe.Template, recipe.Base, recipe.Addition}
	default:
		return recipe.Ingredients
	}
}

// The book chooses item types and a quantity before looking at item
// components. A single cell can draw from several stacks of one type.
// Give interchangeable materials a stable order across requests.
type recipeStockPlan struct {
	choices  [craftTableGrid][]int
	supplies []recipePlacementSupply
	upper    int32
}

func (stock recipeStock) plan(recipe data.Recipe) recipeStockPlan {
	cells := bookRecipeInputs(recipe)
	if len(cells) == 0 || len(cells) > craftTableGrid {
		return recipeStockPlan{}
	}
	var plan recipeStockPlan
	for id, count := range stock {
		if name, ok := world.ItemName(id); ok && count > 0 {
			plan.supplies = append(plan.supplies, recipePlacementSupply{stack: ItemStack{ID: id}, name: name, count: int64(count)})
		}
	}
	slices.SortFunc(plan.supplies, func(a, b recipePlacementSupply) int { return int(a.stack.ID) - int(b.stack.ID) })
	for cell, ingredient := range cells {
		if len(ingredient.Items) == 0 {
			continue
		}
		for i, supply := range plan.supplies {
			if ingredient.Accepts(supply.name) {
				plan.choices[cell] = append(plan.choices[cell], i)
				plan.upper = max(plan.upper, int32(supply.count))
			}
		}
		if len(plan.choices[cell]) == 0 {
			return recipeStockPlan{}
		}
	}
	return plan
}

func (stock recipeStock) fitsGrid(recipe data.Recipe) bool {
	p := stock.plan(recipe)
	if p.upper == 0 {
		return false
	}
	_, ok := matchRecipePlacement(p.choices, p.supplies, 1)
	return ok
}

// The raw total can exceed the item's normal limit. This matters on
// repeats with a higher custom limit, even when the final count is capped.
func (p recipeStockPlan) maximum() int32 {
	lo, hi := int32(0), p.upper
	for lo < hi {
		n := lo + (hi-lo+1)/2
		if _, ok := matchRecipePlacement(p.choices, p.supplies, n); ok {
			lo = n
		} else {
			hi = n - 1
		}
	}
	return lo
}

func (p recipeStockPlan) inputs(want int32) ([craftTableGrid]int32, int32) {
	var ids [craftTableGrid]int32
	for want > 0 {
		match, ok := matchRecipePlacement(p.choices, p.supplies, want)
		if !ok {
			break
		}
		cap := want
		for cell, i := range match {
			if i < 0 {
				continue
			}
			id := p.supplies[i].stack.ID
			ids[cell] = id
			cap = min(cap, maxStackOfID(id))
		}
		if want == cap {
			return ids, want
		}
		want = cap
	}
	return ids, 0
}

// Take the first eligible component variant in player inventory
// order. Only that exact variant can contribute subsequent items.
func pullRecipeIngredient(inv *[slotCount]ItemStack, id, want int32) ItemStack {
	var result ItemStack
	for _, slots := range [][]ItemStack{inv[slotHotbarStart:slotOffhand], inv[slotMainStart:slotHotbarStart]} {
		for i := range slots {
			it := &slots[i]
			if it.ID != id || !usableRecipeStack(*it) || !result.Empty() && !result.Stackable(*it) {
				continue
			}
			n := min(it.Count, want-result.Count)
			result = it.withCount(result.Count + n)
			it.Count -= n
			if it.Count == 0 {
				*it = ItemStack{}
			}
			if result.Count == want {
				return result
			}
		}
	}
	return result
}
