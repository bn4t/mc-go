package server

import (
	"testing"

	"mc-go/internal/world"
)

func openShelfTable(t *testing.T) (*Server, *Session, *openWindow) {
	t.Helper()
	s := New("unused")
	t.Cleanup(s.Stop)
	player := placeSession(t, s, "Cabinet", 6.5, 4, 8.5)
	pos := world.Pos{X: 8, Y: 4, Z: 8}
	block, _ := world.BlockState("crafting_table")
	player.dimension().w.SetBlock(pos, block)
	s.openCraftingTable(player, pos)
	w := player.window
	for _, i := range []int{1, 2, 3, 7, 8, 9} {
		w.craft.slots[i] = ItemStack{ID: world.ItemIDs["stripped_oak_log"], Count: 1}
	}
	s.refreshTableResult(player, w.craft)
	if w.craft.slots[0] != (ItemStack{ID: world.ItemIDs["oak_shelf"], Count: 6}) {
		t.Fatal("missing shelf preview")
	}
	return s, player, w
}

func TestTableResultRevisionWrap(t *testing.T) {
	for _, stale := range []bool{false, true} {
		s, p, w := openShelfTable(t)
		for i := 6; i <= 8; i++ {
			p.inv[slotHotbarStart+i] = ItemStack{ID: world.ItemIDs["quartz"], Count: 2}
		}
		p.windowState = 32766
		click := clickWindowPacket(t, p, w.id, 0, 0, 1)
		if stale {
			p.windowState = 32767
		}
		s.routeClickContainer(p, click)
		// Six result previews, then six input and one destination update,
		// or a single full snapshot in the stale case.
		want := int32(11)
		if stale {
			want = 6
		}
		if p.windowState != want {
			t.Fatalf("stale %v, revision %d, want %d", stale, p.windowState, want)
		}
		for i, it := range w.craft.slots {
			if !it.Empty() {
				t.Fatalf("slot %d still occupied", i)
			}
		}
		for slot := slotMainStart; slot < slotOffhand; slot++ {
			it := p.inv[slot]
			if slot == slotHotbarStart+5 {
				if it != (ItemStack{ID: world.ItemIDs["oak_shelf"], Count: 6}) {
					t.Fatal("six shelves missing at the last free hotbar position")
				}
			} else if it.ID == world.ItemIDs["oak_shelf"] {
				t.Fatalf("extra shelf stack in player slot %d", slot)
			}
		}
	}
}
func TestTableResultRefusal(t *testing.T) {
	s, p, w := openShelfTable(t)
	shelf := w.craft.slots[0]
	before := w.craft.slots
	state := p.windowState
	for _, it := range []ItemStack{shelf.withCount(59), {ID: shelf.ID, Count: 1, Name: "Private"}} {
		p.carriedMuSet(it)
		s.routeClickContainer(p, clickWindowPacket(t, p, w.id, 0, 0, 0))
		if p.carriedBuffer() != it || w.craft.slots != before || p.windowState != state {
			t.Fatal("refused cursor changed the table")
		}
	}
	p.carriedMuSet(ItemStack{})
	for i := slotMainStart; i < slotOffhand; i++ {
		p.inv[i] = ItemStack{ID: world.ItemIDs["cobblestone"], Count: 64}
	}
	s.routeClickContainer(p, clickWindowPacket(t, p, w.id, 0, 0, 1))
	if w.craft.slots != before || p.windowState != state {
		t.Fatal("full inventory consumed a craft")
	}
}
