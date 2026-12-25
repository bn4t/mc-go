package server

import (
	"mc-go/internal/world"
	"testing"
)

// Packet handlers can run after the player moved and before the next
// player pass closes a storage menu. No item may leave in that interval.
func TestStorageMenuLateInput(t *testing.T) {
	for _, name := range []string{"barrel", "hopper", "furnace", "blue_shulker_box", "ender_chest"} {
		t.Run(name, func(t *testing.T) {
			s := New("unused")
			t.Cleanup(s.Stop)
			pl := placeSession(t, s, "Keeper", 6.5, 4, 8.5)
			d := pl.dimension()
			pos := world.Pos{X: 8, Y: 4, Z: 8}
			block, ok := world.BlockState(name)
			if !ok {
				t.Fatal(name)
			}
			d.w.SetBlock(pos, block)
			d.w.SetBlock(world.Pos{X: 8, Y: 5, Z: 8}, world.Air)
			switch name {
			case "hopper":
				s.openHopper(pl, pos)
			case "furnace":
				s.openFurnace(pl, pos)
			case "ender_chest":
				s.openEnderChest(pl, pos)
			default:
				s.openContainer(pl, pos)
			}
			w := pl.window
			if w == nil || !blockMenuStillValid(pl, w) {
				t.Fatal("missing menu")
			}
			stored := ItemStack{ID: world.ItemIDs["diamond"], Count: 3}
			pl.setMenuStack(0, stored)
			click := clickWindowPacket(t, pl, w.id, 0, 0, 0)
			pl.setPos(20, 4, 8.5, 0, 0, true)
			s.handleContainerClick776(pl, click)
			if pl.window != w || pl.windowState != 1 || pl.menuStack(0) != stored || !pl.carriedBuffer().Empty() {
				t.Fatal("out-of-range click changed storage or retired the menu")
			}
			pl.setPos(6.5, 4, 8.5, 0, 0, true)
			if !blockMenuStillValid(pl, w) {
				t.Fatal("return before player tick should keep the menu")
			}
			s.setSilentBlockWithPolicy(d, pos, world.Air, true, false)
			s.setSilentBlockWithPolicy(d, pos, block, true, false)
			if blockMenuStillValid(pl, w) {
				t.Fatal("a fresh block entity revived an old menu")
			}
			pl.setMenuStack(0, stored)
			s.handleContainerClick776(pl, click)
			if pl.window != w || pl.windowState != 1 || !pl.carriedBuffer().Empty() || pl.menuStack(0) != stored {
				t.Fatal("late click on detached storage")
			}
			s.validateBlockMenu(pl)
			if pl.window != nil || s.retireMenu(pl, w) {
				t.Fatal("expected a single retirement")
			}
		})
	}
}

func TestEnderChestAccessLifetime(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	a := placeSession(t, s, "First", 6.5, 4, 8.5)
	b := placeSession(t, s, "Second", 10.5, 4, 8.5)
	d := a.dimension()
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	block, _ := world.BlockState("ender_chest")
	d.w.SetBlock(pos, block)
	s.openEnderChest(a, pos)
	s.openEnderChest(b, pos)
	first := a.window.enderAccess
	if first == nil || b.window.enderAccess != first || first.viewers != 2 {
		t.Fatal("missing shared access")
	}
	stack := ItemStack{ID: world.ItemIDs["emerald"], Count: 5}
	a.setMenuStack(0, stack)
	if !b.menuStack(0).Empty() {
		t.Fatal("shared player inventory")
	}
	s.retireMenu(a, a.window)
	if first.viewers != 1 || !blockMenuStillValid(b, b.window) {
		t.Fatal("closing one viewer closed the other")
	}
	s.setSilentBlockWithPolicy(d, pos, world.Air, true, false)
	s.setSilentBlockWithPolicy(d, pos, block, true, false)
	s.openEnderChest(a, pos)
	if blockMenuStillValid(b, b.window) || a.window.enderAccess == first || a.menuStack(0) != stack {
		t.Fatal("wrong identity or lost ender items after replacement")
	}
	s.validateBlockMenu(b)
	if b.window != nil || first.viewers != 0 || !blockMenuStillValid(a, a.window) {
		t.Fatal("old viewer interfered with new chest")
	}
	s.retireMenu(a, a.window)
	if len(d.enderAccess) != 0 {
		t.Fatal("retained access after last close")
	}
}
