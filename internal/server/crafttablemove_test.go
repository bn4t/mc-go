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

// The table and player storage coordinates differ by one. Exercise both
// ends of each range and verify no swap aliases the adjacent menu cell.
func TestTableInputMapping(t *testing.T) {
	s, p, w := openShelfTable(t)
	for slot := 1; slot < craftTableSlots; slot++ {
		drainAcks(t, p)
		before := w.craft.slots
		for i := slotMainStart; i < slotOffhand; i++ {
			p.inv[i] = ItemStack{ID: world.ItemIDs["oak_log"], Count: int32(i)}
		}
		p.inv[slotOffhand] = ItemStack{ID: world.ItemIDs["stick"], Count: 7}
		saved := p.inv
		click := func() { s.routeClickContainer(p, clickWindowPacket(t, p, w.id, int16(slot), 40, 2)) }
		click()
		expected, inv := before, saved
		if slot <= 9 {
			expected[slot], inv[slotOffhand] = saved[slotOffhand], before[slot]
			expected[0] = ItemStack{}
		} else {
			inv[slot-1], inv[slotOffhand] = saved[slotOffhand], saved[slot-1]
		}
		if p.inv != inv || w.craft.slots != expected {
			t.Fatalf("wrong swap at table slot %d", slot)
		}
		click()
		if p.inv != saved || w.craft.slots != before {
			t.Fatalf("return swap at table slot %d changed other slots", slot)
		}
	}
}

func TestTableInputRevisionWrap(t *testing.T) {
	s, p, w := openShelfTable(t)
	p.setMode(GameModeSurvival)
	original := w.craft.slots
	p.windowState = 32767
	s.routeClickContainer(p, clickWindowPacket(t, p, w.id, 1, 0, 0))
	// Removing the final log publishes two previews and a cell correction.
	if p.windowState != 2 || !w.craft.slots[0].Empty() || !w.craft.slots[1].Empty() || p.carriedBuffer() != original[1] {
		t.Fatalf("take at wrap, revision %d", p.windowState)
	}
	put := clickWindowPacket(t, p, w.id, 1, 0, 0)
	p.windowState = 32767
	s.routeClickContainer(p, put)
	// Stale placement publishes its preview before the full menu.
	if p.windowState != 1 || w.craft.slots != original || !p.carriedBuffer().Empty() {
		t.Fatalf("stale return at wrap, revision %d", p.windowState)
	}
	before := p.inv
	for _, bad := range []struct {
		slot   int16
		button byte
		mode   int32
	}{
		{1, 2, 0}, {1, 2, 1}, {1, 9, 2}, {1, 39, 2}, {1, 41, 2}, {1, 0, 3}, {46, 0, 0},
	} {
		s.routeClickContainer(p, clickWindowPacket(t, p, w.id, bad.slot, bad.button, bad.mode))
		if p.inv != before || w.craft.slots != original || !p.carriedBuffer().Empty() {
			t.Fatalf("rejected action %+v changed inventory", bad)
		}
	}
	p.setMode(GameModeCreative)
	s.routeClickContainer(p, clickWindowPacket(t, p, w.id, 1, 0, 3))
	if p.carriedBuffer() != original[1].withCount(64) || w.craft.slots != original || p.inv != before {
		t.Fatal("creative clone failed to fill only the cursor")
	}
}

func TestMapCraftingTableCapacity(t *testing.T) {
	for _, blocked := range []bool{true, false} {
		s, p, w := openShelfTable(t)
		id := s.maps.create(p.dimension().name, 16, -42)
		if id != 0 {
			t.Fatalf("first map %d", id)
		}
		base := ItemStack{ID: world.ItemIDs["filled_map"], Count: 1, MapID: id + 1}
		for i := 1; i <= 9; i++ {
			w.craft.slots[i] = ItemStack{ID: world.ItemIDs["paper"], Count: 2}
		}
		w.craft.slots[5] = base
		s.refreshTableResult(p, w.craft)
		preview := base
		preview.MapPost = mapPostScale
		result := base
		result.MapID++
		if w.craft.slots[0] != preview {
			t.Fatalf("preview %+v", w.craft.slots[0])
		}
		for i := slotMainStart; i < slotOffhand; i++ {
			p.inv[i] = ItemStack{ID: world.ItemIDs["quartz"], Count: 64}
		}
		shift := func(btn byte) { s.routeClickContainer(p, clickWindowPacket(t, p, w.id, 0, btn, 1)) }
		next := int64(3)
		if blocked {
			next = 2
			untouched := w.craft.slots
			untouched[0] = result
			inventory := p.inv
			p.windowState = 32767
			for _, btn := range []byte{0, 1} {
				shift(btn)
				if w.craft.slots != untouched || p.inv != inventory || p.windowState != 0 || s.maps.next != next {
					t.Fatalf("blocked shift %d: output %+v, state %d, next %d", btn, w.craft.slots[0], p.windowState, s.maps.next)
				}
			}
		}
		p.inv[slotOffhand-1] = ItemStack{}
		shift(0)
		if got := p.inv[slotOffhand-1]; got != result || !w.craft.slots[0].Empty() || !w.craft.slots[5].Empty() || s.maps.next != next {
			t.Fatalf("blocked=%v: got %+v, output %+v, center %+v, next %d", blocked, got, w.craft.slots[0], w.craft.slots[5], s.maps.next)
		}
		for _, i := range []int{1, 2, 3, 4, 6, 7, 8, 9} {
			if w.craft.slots[i].Count != 1 {
				t.Fatalf("paper in %d: %+v", i, w.craft.slots[i])
			}
		}
		for id := int32(1); id < int32(next); id++ {
			md, ok := s.maps.get(id)
			if !ok || md.scale != 1 || md.dimension != p.dimension().name || s.maps.dirty[id].revision != md.revision || md.revision == 0 {
				t.Fatalf("derived map %d: present %v, scale %d, save revision %d", id, ok, md.scale, md.revision)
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
