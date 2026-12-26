package server

import (
	"bytes"
	"testing"

	"mc-go/internal/data"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestFurnaceBookFrame(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "FurnaceBook", 7.5, 70, 9.5)
	p.setMode(GameModeSurvival)
	d := p.dimension()
	pos := world.Pos{X: 7, Y: 70, Z: 8}
	block, ok := world.BlockState("furnace")
	if !ok {
		t.Fatal("missing furnace")
	}
	d.w.SetBlock(pos, block)
	f := s.furnaceAt(d, pos)
	w := &openWindow{id: 6, kind: f.kind, furnace: f, dim: d, pos: pos}
	p.window = w
	p.windowState = 32767
	raw := ItemStack{ID: world.ItemIDs["raw_iron"], Count: 20}
	p.inv[slotHotbarStart+1] = raw
	coal := ItemStack{ID: world.ItemIDs["coal"], Count: 3}
	f.slots[furnaceFuel] = coal
	iron := recipeIndex["iron_ingot_from_smelting_raw_iron"]
	send := func(window int32, index int, all bool) {
		var q protocol.Buffer
		q.VarInt(window)
		q.VarInt(displayIDs[index])
		q.Bool(all)
		s.handlePlaceRecipe(p, protocol.Packet{ID: IDPlayPlaceRecipeSB, Data: q.Bytes()})
	}
	send(6, iron, false)
	p.unlockRecipe(iron)
	send(5, iron, true)
	p.setMode(GameModeSpectator)
	send(6, iron, true)
	p.setMode(GameModeSurvival)
	if len(p.sendCh) != 0 || p.inv[slotHotbarStart+1] != raw || !f.slots[furnaceInput].Empty() || w.commandUpdates != nil {
		t.Fatal("locked, wrong-window or spectator request edited the furnace")
	}
	for range 6 {
		send(6, iron, false)
	}
	if f.slots[furnaceInput] != raw.withCount(6) || p.inv[slotHotbarStart+1] != raw.withCount(14) || f.slots[furnaceFuel] != coal || f.cookTotal != 200 {
		t.Fatalf("input %d available %d total %d", f.slots[furnaceInput].Count, p.inv[slotHotbarStart+1].Count, f.cookTotal)
	}
	if len(p.sendCh) != 0 || p.windowState != 32767 {
		t.Fatal("published slots before the player frame")
	}
	s.flushMenuCommandUpdates(p)
	s.flushMenuCommandUpdates(p)
	if len(p.sendCh) != 3 || p.windowState != 1 {
		t.Fatalf("got %d packets at state %d", len(p.sendCh), p.windowState)
	}
	for i, slot := range []int16{0, 31} {
		packet := materializeOutboundPacket(t, p, <-p.sendCh)
		var want protocol.Buffer
		want.VarInt(w.id)
		want.VarInt(int32(i))
		want.Short(slot)
		p.writeSlot(&want, []ItemStack{raw.withCount(6), raw.withCount(14)}[i])
		if packet.id != IDPlayContainerSlot || !bytes.Equal(packet.data, want.Bytes()) {
			t.Fatalf("slot %d: %x", slot, packet.data)
		}
	}
	if p := materializeOutboundPacket(t, p, <-p.sendCh); p.id != IDPlayContainerProperty || !bytes.Equal(p.data, []byte{6, 0, 3, 0, 200}) {
		t.Fatalf("cook property %x", p.data)
	}
	// A removed and replaced furnace must never be mutated using an old menu.
	d.furnaces.mu.Lock()
	d.furnaces.furnaces[pos] = &furnaceData{kind: f.kind}
	d.furnaces.mu.Unlock()
	send(6, iron, true)
	if f.slots[furnaceInput].Count != 6 || p.inv[slotHotbarStart+1].Count != 14 || w.commandUpdates != nil {
		t.Fatal("stale menu transferred items")
	}
}

func TestFurnaceBookSupplies(t *testing.T) {
	raw := ItemStack{ID: world.ItemIDs["raw_iron"], Count: 5}
	var inv [slotCount]ItemStack
	inv[slotHotbarStart] = raw
	inv[slotHotbarStart].Name = "custom"
	inv[slotHotbarStart+1] = raw
	inv[slotHotbarStart+1].Ench = "unbreaking:1"
	inv[slotHotbarStart+2] = raw
	inv[slotHotbarStart+2].Limits.MaxStackSize = 4
	inv[slotMainStart] = raw
	inv[slotOffhand] = raw
	stock := furnaceRecipeStock(&inv, &furnaceData{})
	if got := stock[raw.ID]; got != 9 {
		t.Fatalf("usable ingredient count %d", got)
	}
	iron, _ := data.RecipeByID("iron_ingot_from_smelting_raw_iron")
	if _, _, edit := stock.furnaceRequest(iron, inv[slotHotbarStart+2].withCount(4), true); edit {
		t.Fatal("full stack allowed a repeat")
	}
	if got := pullRecipeIngredient(&inv, raw.ID, 9); got.Count != 5 || got.stackLimit() != 4 || inv[slotMainStart] != raw || inv[slotOffhand] != raw {
		t.Fatalf("mixed incompatible ingredients, count %d", got.Count)
	}
	damaged := ItemStack{ID: world.ItemIDs["iron_sword"], Count: 1, Damage: 1}
	if usableRecipeStack(damaged) || !usableRecipeStack(ItemStack{ID: damaged.ID, Count: 1}) {
		t.Fatal("damage eligibility")
	}
	for _, n := range []int32{3, 4} {
		table, _ := data.RecipeByID("crafting_table")
		stock := recipeStock{world.ItemIDs["oak_planks"]: 1, world.ItemIDs["birch_planks"]: n - 1}
		_, _, clear := stock.furnaceRequest(table, ItemStack{}, false)
		if clear != (n == 3) {
			t.Errorf("clearing for %d planks: %t", n, clear)
		}
	}
}

func TestRecipeGhostMapDisplays(t *testing.T) {
	profile, _ := javaProfileFor(ProtocolVersion)
	index := recipeIndex["map_cloning"]
	first := displayIDs[index]
	for n := int32(0); n <= 9; n++ {
		display := profile.ghostRecipeDisplay(index, first+n-1)
		if n == 0 || n == 9 {
			if display != nil {
				t.Fatalf("display outside range %d", n)
			}
			continue
		}
		r := protocol.NewPacketReader(display)
		typ, e := r.VarInt()
		slots, err := r.VarInt()
		if e != nil || err != nil || typ != displayShapeless || slots != 1+n {
			t.Fatalf("map display %d got type %d slots %d", n, typ, slots)
		}
	}
}
