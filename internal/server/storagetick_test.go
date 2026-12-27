package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestStorageTickRegistration(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	top := world.Pos{X: 3, Y: 71, Z: 3}
	bottom := world.Pos{X: 3, Y: 70, Z: 3}
	s.setBlockAndBroadcast("T", top, world.BlockStateMust("hopper"))
	s.setBlockAndBroadcast("T", bottom, world.BlockStateMust("furnace"))
	h, f := s.hopperAt(d, top), s.furnaceAt(d, bottom)
	first := d.orderedStorage()
	if len(first) != 2 || first[0].hopper != h || first[1].furnace != f {
		t.Fatal("wrong initial order")
	}
	s.ensureFurnace(d, bottom)
	s.ensureHopper(d, top)
	if again := d.orderedStorage(); len(again) != 2 || &again[0] != &first[0] || again[0].hopper != h {
		t.Fatal("lookup reordered the tickers")
	}
	if n := testing.AllocsPerRun(10, func() { _ = d.orderedStorage() }); n != 0 {
		t.Fatalf("stable storage rebuilt, %g allocations", n)
	}
	sand := ItemStack{ID: world.ItemIDs["sand"], Count: 1}
	coal := ItemStack{ID: world.ItemIDs["coal"], Count: 2}
	h.slots[0] = sand
	f.slots[furnaceFuel] = coal
	s.storageTickStep()
	if f.burn != 1600 || f.cook != 1 || f.slots[furnaceInput] != sand || h.cooldown != 8 {
		t.Fatal("hopper placed first did not supply this tick", f.burn, f.cook, h.cooldown)
	}
	// Replacing just the hopper puts the furnace first. Do not tick the
	// original or let the furnace consume the delivery a tick early.
	s.setBlockAndBroadcast("T", top, world.BlockStateMust("air"))
	s.setBlockAndBroadcast("T", top, world.BlockStateMust("hopper"))
	next := s.hopperAt(d, top)
	if next == h {
		t.Fatal("replacement kept old instance")
	}
	next.slots[0] = sand
	f.slots[furnaceInput] = ItemStack{}
	f.burn, f.cook = 0, 0
	s.storageTickStep()
	if h.cooldown != 8 || next.cooldown != 8 || f.slots[furnaceInput] != sand || f.burn != 0 || f.cook != 0 {
		t.Fatal("replacement ticked before furnace", h.cooldown, next.cooldown, f.burn, f.cook)
	}
	s.storageTickStep()
	if f.burn != 1600 || f.cook != 1 || next.cooldown != 7 {
		t.Fatal("delayed input was not cooked", f.burn, f.cook)
	}
	s.setBlockAndBroadcast("T", top, world.BlockStateMust("air"))
	s.setBlockAndBroadcast("T", bottom, world.BlockStateMust("air"))
	if len(d.orderedStorage()) != 0 {
		t.Fatal("removed blocks still tick")
	}
}
