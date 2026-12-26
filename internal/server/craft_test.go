package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestCraftLogToPlanks(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Crafter", 0.5, 0.5, 0.5)
	sess.setStack(slotCraftStart, ItemStack{ID: world.ItemIDs["oak_log"], Count: 1})
	s.refreshCraftResult(sess)
	if got := sess.stackAt(slotCraftResult); got != (ItemStack{ID: world.ItemIDs["oak_planks"], Count: 4}) {
		t.Fatalf("result = %+v, want 4 oak planks", got)
	}
	// Take one craft: cursor gets the planks, grid clears.
	s.handleCraftResultClick(sess, 0, 0)
	if got := sess.carried; got != (ItemStack{ID: world.ItemIDs["oak_planks"], Count: 4}) {
		t.Fatalf("carried = %+v", got)
	}
	if !sess.stackAt(slotCraftStart).Empty() || !sess.stackAt(slotCraftResult).Empty() {
		t.Fatal("grid or result not consumed")
	}
}

func TestCraftSticks(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Crafter", 0.5, 0.5, 0.5)
	planks := world.ItemIDs["oak_planks"]
	sess.setStack(slotCraftStart, ItemStack{ID: planks, Count: 1})
	sess.setStack(slotCraftStart+2, ItemStack{ID: planks, Count: 1})
	s.refreshCraftResult(sess)
	if got := sess.stackAt(slotCraftResult); got != (ItemStack{ID: world.ItemIDs["stick"], Count: 4}) {
		t.Fatalf("sticks result = %+v", got)
	}
}

func TestCraftCraftingTable(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Crafter", 0.5, 0.5, 0.5)
	planks := world.ItemIDs["oak_planks"]
	for i := int16(slotCraftStart); i < slotCraftStart+4; i++ {
		sess.setStack(i, ItemStack{ID: planks, Count: 1})
	}
	s.refreshCraftResult(sess)
	if got := sess.stackAt(slotCraftResult); got != (ItemStack{ID: world.ItemIDs["crafting_table"], Count: 1}) {
		t.Fatalf("table result = %+v", got)
	}
}

func TestCraftNoMatchClearsResult(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Crafter", 0.5, 0.5, 0.5)
	sess.setStack(slotCraftResult, ItemStack{ID: world.ItemIDs["stick"], Count: 4})
	sess.setStack(slotCraftStart, ItemStack{ID: world.ItemIDs["bedrock"], Count: 1})
	s.refreshCraftResult(sess)
	if !sess.stackAt(slotCraftResult).Empty() {
		t.Fatalf("stale result = %+v", sess.stackAt(slotCraftResult))
	}
}

func TestCraftingTableMenu(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Crafter", 0.5, 0.5, 0.5)
	pos := world.Pos{X: 4, Y: 4, Z: 4}
	table, _ := world.BlockState("crafting_table")
	s.setBlockAndBroadcast("Crafter", pos, table)
	s.openCraftingTable(sess, pos)
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	if w == nil || w.craft == nil {
		t.Fatal("crafting window not open")
	}
	// 2x2 planks in the top-left of the 3x3 grid: place one per slot
	// with right-clicks from a carried stack.
	planks := world.ItemIDs["oak_planks"]
	grid := []int{1, 2, 4, 5}
	sess.carriedMuSet(ItemStack{ID: planks, Count: 4})
	for _, slot := range grid {
		s.handleCraftTableClick(sess, w, w.craft, int16(slot), 1, 0)
	}
	if got := w.craft.slots[0]; got != (ItemStack{ID: world.ItemIDs["crafting_table"], Count: 1}) {
		t.Fatalf("table result = %+v", got)
	}
	// Take the result.
	s.handleCraftTableClick(sess, w, w.craft, 0, 0, 0)
	if got := sess.carriedBuffer(); got != (ItemStack{ID: world.ItemIDs["crafting_table"], Count: 1}) {
		t.Fatalf("carried = %+v", got)
	}
	for _, slot := range grid {
		if !w.craft.slots[slot].Empty() {
			t.Fatalf("grid slot %d not consumed: %+v", slot, w.craft.slots[slot])
		}
	}
}

func TestCraftingTableFurnaceRecipe(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Crafter", 0.5, 0.5, 0.5)
	pos := world.Pos{X: 4, Y: 4, Z: 4}
	table, _ := world.BlockState("crafting_table")
	s.setBlockAndBroadcast("Crafter", pos, table)
	s.openCraftingTable(sess, pos)
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()
	cobble := world.ItemIDs["cobblestone"]
	for _, slot := range []int{1, 2, 3, 4, 6, 7, 8, 9} {
		w.craft.slots[slot] = ItemStack{ID: cobble, Count: 1}
	}
	s.refreshTableResult(sess, w.craft)
	if got := w.craft.slots[0]; got != (ItemStack{ID: world.ItemIDs["furnace"], Count: 1}) {
		t.Fatalf("furnace result = %+v", got)
	}
}

func TestPlayerResultPickupCredit(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "HalfCraft", .5, 70, .5)
	p.setStack(slotCraftStart, ItemStack{ID: world.ItemIDs["oak_log"], Count: 4})
	s.refreshCraftResult(p)
	planks := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 4}
	for i, step := range []struct {
		held                int32
		button              byte
		count, credit, logs int32
	}{
		{0, 1, 4, 2, 3}, {4, 1, 8, 6, 2}, {63, 1, 63, 6, 2}, {60, 1, 64, 10, 1}, {0, 0, 4, 14, 0},
	} {
		p.carried = ItemStack{}
		if step.held > 0 {
			p.carried = planks.withCount(step.held)
		}
		s.routeClickContainer(p, clickPacket(t, p, 0, step.button, 0))
		got := p.ensureStats().counts[statKey{statCrafted, planks.ID}]
		if p.carried != planks.withCount(step.count) || got != step.credit || p.inv[slotCraftStart].Count != step.logs {
			t.Fatalf("step %d carried %d, credited %d, logs %d", i, p.carried.Count, got, p.inv[slotCraftStart].Count)
		}
	}
}

func TestPlayerCraftResultStateWrap(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "CraftWrap", .5, 70, .5)
	p.invState.Store(32766)
	plank := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 1}
	sticks := ItemStack{ID: world.ItemIDs["stick"], Count: 4}
	p.inv[1], p.inv[3], p.inv[0] = plank, plank, sticks
	// The cursor cannot merge a differently named version of the result.
	p.carried = sticks
	p.carried.Name = "Other"
	if _, ok := p.takeCraftResult(true, 0); ok || p.inv[1] != plank || p.inv[3] != plank || p.inv[0] != sticks || p.carried.Name != "Other" {
		t.Fatal("incompatible cursor changed the recipe or cursor")
	}
	p.carried = ItemStack{}
	s.routeClickContainer(p, clickPacket(t, p, slotCraftResult, 1, 0))
	// Two intermediate previews and two input corrections advance the
	// revision independently. The cursor update leaves it unchanged.
	if p.invState.Load() != 2 || p.carried != sticks || !p.inv[0].Empty() || !p.inv[1].Empty() || !p.inv[3].Empty() {
		t.Fatalf("state %d, cursor %d x %d", p.invState.Load(), p.carried.Count, p.carried.ID)
	}
}

func TestPlayerQuickCraftStateWrap(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "ShiftCraft", .5, 70, .5)
	p.invState.Store(32766)
	planks := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 4}
	p.inv[0] = planks
	p.inv[1] = ItemStack{ID: world.ItemIDs["oak_log"], Count: 18}
	p.inv[slotOffhand] = planks
	p.carried = planks
	s.routeClickContainer(p, clickPacket(t, p, slotCraftResult, 0, 1))

	// Eighteen previews and three slot corrections. The empty cursor
	// prediction also needs a correction without a revision change.
	if p.invState.Load() != 19 || p.inv[43] != planks.withCount(8) || p.inv[44] != planks.withCount(64) ||
		!p.inv[0].Empty() || !p.inv[1].Empty() || p.inv[slotOffhand] != planks || p.carried != planks {
		t.Fatalf("state %d, output stacks %d/%d, offhand %d, cursor %d", p.invState.Load(), p.inv[43].Count, p.inv[44].Count, p.inv[slotOffhand].Count, p.carried.Count)
	}
}
