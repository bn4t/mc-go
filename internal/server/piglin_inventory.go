package server

import "mc-go/internal/nbt"

const piglinInventorySize = 8

// A missing or non-list Inventory leaves the live container alone.
// A supplied list replaces it, including when all entries are invalid.
// CannotHunt uses its own numeric byte default on every reload.
func (e *Entity) loadPiglinInventory(cannotHunt, inventory any) {
	b, _ := numericNBTElement[byte](cannotHunt)
	e.CannotHunt = b != 0
	raw, ok := inventory.(nbt.List)
	if !ok {
		return
	}
	e.PiglinInventory = nil
	for _, v := range raw.Items {
		if stack := savedEntityStack(v); !stack.Empty() {
			e.storePiglinStack(stack)
		}
	}
}

// Even a piglin with a free main hand needs room for at least one
// matching nugget before it can pick up the stack.
func (e *Entity) canStorePiglinStack(in ItemStack) bool {
	if len(e.PiglinInventory) < piglinInventorySize {
		return true
	}
	limit := maxStackOfID(in.ID)
	for _, cur := range e.PiglinInventory {
		if cur.Count < limit && cur.Stackable(in) {
			return true
		}
	}
	return false
}

// Piglin uses SimpleContainer insertion order. Fill matching stacks
// before allocating a new slot. A single oversized entry occupies one
// vacant slot and is clamped to its item limit.
func (e *Entity) storePiglinStack(in ItemStack) ItemStack {
	if in.Empty() {
		return ItemStack{}
	}
	limit := maxStackOfID(in.ID)
	for i, cur := range e.PiglinInventory {
		if cur.Count >= limit || !cur.Stackable(in) {
			continue
		}
		moved := min(limit-cur.Count, in.Count)
		e.PiglinInventory[i].Count += moved
		in.Count -= moved
		if in.Count == 0 {
			return ItemStack{}
		}
	}
	if len(e.PiglinInventory) >= piglinInventorySize {
		return in
	}
	in.Count = min(in.Count, limit)
	e.PiglinInventory = append(e.PiglinInventory, in)
	return ItemStack{}
}

func (e *Entity) piglinInventoryNBT() nbt.List {
	list := nbt.List{Elem: nbt.TagCompound}
	for _, it := range e.PiglinInventory {
		list.Items = append(list.Items, itemNBT(it))
	}
	return list
}
