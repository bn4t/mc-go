package server

import (
	"mc-go/internal/protocol"
	"mc-go/internal/world"
	"testing"
)

// The player can move or the backing block can change after the last
// menu broadcast but before the next player pass retires this window.
func TestWorkstationLateInput(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	pl := placeSession(t, s, "Smith", 6.5, 4, 8.5)
	pl.setMode(GameModeCreative)
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	containerPlace(t, s, "anvil", pos)
	s.openContainer(pl, pos)
	w := pl.window
	pick := ItemStack{ID: world.ItemIDs["iron_pickaxe"], Count: 1}
	w.container.slots[anvilLeft] = pick
	rename := func(name string) {
		var out protocol.Buffer
		out.String(name)
		s.handleRenameItem(pl, protocol.Packet{ID: IDPlayRenameItemSB, Data: out.Bytes()})
	}
	change := func(block string) {
		t.Helper()
		state, ok := world.BlockState(block)
		if !ok {
			t.Fatal(block)
		}
		pl.dimension().w.SetBlock(pos, state)
	}
	for _, block := range []string{"anvil", "chipped_anvil", "damaged_anvil"} {
		change(block)
		s.validateBlockMenu(pl)
		if pl.window != w {
			t.Fatalf("lost menu on %s", block)
		}
		rename(block)
		if w.pendingName != block || w.container.slots[anvilResult].Name != block || w.container.anvilCost != 1 {
			t.Fatalf("rename failed on %s", block)
		}
	}
	click := clickWindowPacket(t, pl, w.id, anvilLeft, 0, 0)
	reject := func(why string) {
		t.Helper()
		before := pl.windowState
		rename("late")
		s.handleContainerClick776(pl, click)
		if pl.window != w || pl.windowState != before || w.pendingName != "damaged_anvil" || w.container.slots[anvilLeft] != pick || !pl.carriedBuffer().Empty() {
			t.Fatalf("%s changed an invalid menu", why)
		}
	}
	pl.setPos(17.99, 4, 8.5, 0, 0, true)
	reject("outside")
	pl.setPos(6.5, 4, 8.5, 0, 0, true)
	change("smithing_table")
	reject("replacement")
	s.validateBlockMenu(pl)
	if pl.window != nil || pl.stackAt(slotHotbarStart) != pick || !pl.stackAt(slotHotbarStart+1).Empty() || s.retireMenu(pl, w) {
		t.Fatal("expected one return of the original pick and no output")
	}
}

func TestCraftingStationValidity(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	pl := placeSession(t, s, "Maker", 6.5, 4, 8.5)
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	table, _ := world.BlockState("crafting_table")
	pl.dimension().w.SetBlock(pos, table)
	s.openCraftingTable(pl, pos)
	w := pl.window
	if w == nil || w.dim != pl.dimension() {
		t.Fatal("missing crafting dimension")
	}
	pl.setMode(GameModeSurvival)
	pl.setPos(17.46, 4, 8.5, 0, 0, true)
	if !blockMenuStillValid(pl, w) {
		t.Fatal("expected survival reach to include nearest face")
	}
	pl.setPos(17.49, 4, 8.5, 0, 0, true)
	if blockMenuStillValid(pl, w) {
		t.Fatal("survival reach did not use eye height")
	}
	pl.setMode(GameModeCreative)
	if !blockMenuStillValid(pl, w) {
		t.Fatal("missing creative reach bonus")
	}
	w.dim = s.dims[dimNether]
	if blockMenuStillValid(pl, w) {
		t.Fatal("crafting across dimensions")
	}
}

func TestPrivateWorkstationStorage(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	a := placeSession(t, s, "Owner", 6.5, 4, 8.5)
	b := placeSession(t, s, "Visitor", 10.5, 4, 8.5)
	a.id = 1
	s.track(a)
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	base := containerPlace(t, s, "anvil", pos)
	s.openContainer(a, pos)
	pick := ItemStack{ID: world.ItemIDs["iron_pickaxe"], Count: 1}
	a.window.container.slots[anvilLeft] = pick
	var rename protocol.Buffer
	rename.String("Owner")
	s.handleRenameItem(a, protocol.Packet{ID: IDPlayRenameItemSB, Data: rename.Bytes()})
	s.openContainer(b, pos)
	if a.window.container == b.window.container || a.window.container == base || b.window.container == base {
		t.Fatal("workstation slots leaked to the block or a second menu")
	}
	for _, c := range []*containerData{base, b.window.container} {
		if c.anvilCost != 0 || !c.slots[anvilLeft].Empty() || !c.slots[anvilResult].Empty() {
			t.Fatal("shared input or preview")
		}
	}
	s.retireMenu(b, b.window)
	if !b.stackAt(slotHotbarStart).Empty() || a.window.container.slots[anvilResult].Name != "Owner" {
		t.Fatal("visitor took or invalidated owner's preview")
	}
	// The menu remains valid when the anvil degrades. Removing it
	// completely returns just the input, without world drops.
	containerPlace(t, s, "damaged_anvil", pos)
	s.validateBlockMenu(a)
	if a.window == nil || a.window.container.slots[anvilLeft] != pick {
		t.Fatal("anvil damage lost the input")
	}
	s.setBlockAndBroadcast("x", pos, world.Air)
	s.validateBlockMenu(a)
	if a.window != nil || a.stackAt(slotHotbarStart) != pick || a.pendingInventoryChanges.Load()&(1<<slotHotbarStart) == 0 {
		t.Fatal("missing original input or pending hotbar update")
	}
	for _, e := range s.entities.All() {
		if !e.Item.Empty() {
			t.Fatalf("workstation spilled %+v", e.Item)
		}
	}
}

func TestCraftingStationPickupRevisions(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	pl := placeSession(t, s, "Buttons", 6.5, 4, 8.5)
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	block, _ := world.BlockState("crafting_table")
	pl.dimension().w.SetBlock(pos, block)
	s.openCraftingTable(pl, pos)
	w := pl.window
	pl.windowState = 32766
	pl.carriedMuSet(ItemStack{ID: world.ItemIDs["oak_planks"], Count: 1})
	s.handleContainerClick776(pl, clickWindowPacket(t, pl, w.id, 1, 0, 0))
	if pl.windowState != 0 || !pl.carriedBuffer().Empty() || w.craft.slots[0].ID != world.ItemIDs["oak_button"] || w.craft.slots[1].Count != 1 {
		t.Fatalf("result and input should consume revisions 32767 and 0, got %d", pl.windowState)
	}
}
