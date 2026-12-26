package server

import (
	"bytes"
	"testing"

	"mc-go/internal/data"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestBookGridFrames(t *testing.T) {
	for _, table := range []bool{false, true} {
		title := "PlayerGrid"
		if table {
			title = "TableGrid"
		}
		t.Run(title, func(t *testing.T) {
			s := New("unused")
			t.Cleanup(s.Stop)
			sess := placeSession(t, s, title, 7.5, 70, 9.5)
			sess.setMode(GameModeSurvival)
			var window int32
			state := int32(32767)
			sess.invState.Store(state)
			planks := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 32}
			button := ItemStack{ID: world.ItemIDs["oak_button"], Count: 1}
			sticks := ItemStack{ID: world.ItemIDs["stick"], Count: 4}
			sess.inv[slotHotbarStart+1] = planks
			first, second, storage := int16(1), int16(3), int16(37)
			if table {
				d := sess.dimension()
				pos := world.Pos{X: 7, Y: 70, Z: 8}
				block, ok := world.BlockState("crafting_table")
				if !ok {
					t.Fatal("crafting table")
				}
				d.w.SetBlock(pos, block)
				window = 9
				sess.window = &openWindow{id: window, kind: menuCrafting, craft: &craftTable{}, dim: d, pos: pos}
				sess.windowState = state
				first, second, storage = 2, 5, 38
			}
			index := recipeIndex["stick"]
			sess.unlockRecipe(index)
			var request protocol.Buffer
			request.VarInt(window)
			request.VarInt(displayIDs[index])
			request.Bool(false)
			check := func(slot int16, it ItemStack) {
				t.Helper()
				if len(sess.sendCh) == 0 {
					t.Fatalf("no slot %d after state %d", slot, state)
				}
				state = (state + 1) & 32767
				var want protocol.Buffer
				want.VarInt(window)
				want.VarInt(state)
				want.Short(slot)
				sess.writeSlot(&want, it)
				got := materializeOutboundPacket(t, sess, <-sess.sendCh)
				if got.id != IDPlayContainerSlot || !bytes.Equal(got.data, want.Bytes()) {
					t.Fatalf("slot %d got %x=%x want %x", slot, got.id, got.data, want.Bytes())
				}
			}
			for step := range 6 {
				s.handlePlaceRecipe(sess, protocol.Packet{ID: IDPlayPlaceRecipeSB, Data: request.Bytes()})
				if !table {
					initial := ItemStack{}
					if step > 0 {
						initial = button
					}
					for _, it := range []ItemStack{initial, initial, {}, {}, button} {
						check(0, it)
					}
				}
				check(0, sticks)
				if len(sess.sendCh) != 0 {
					t.Fatalf("early slot on step %d", step)
				}
			}
			for range 2 {
				s.flushMenuCommandUpdates(sess)
				s.flushInventoryChanges(sess)
			}
			check(first, planks.withCount(6))
			check(second, planks.withCount(6))
			check(storage, planks.withCount(20))
			if len(sess.sendCh) != 0 || sess.pendingRecipeSlots != nil {
				t.Fatal("unconsumed recipe edits")
			}
		})
	}
}

func TestBookGridAssignment(t *testing.T) {
	oak := world.ItemIDs["oak_planks"]
	birch := world.ItemIDs["birch_planks"]
	r := data.Recipe{Type: data.CraftingShapeless, Ingredients: []data.Ingredient{
		{Items: []string{"oak_planks", "birch_planks"}},
		{Items: []string{"oak_planks"}},
	}}
	plan := recipeStock{oak: 7, birch: 6}.plan(r)
	ids, n := plan.inputs(plan.maximum())
	if n != 6 || ids[0] != birch || ids[1] != oak {
		t.Fatalf("constrained assignments %v x %d", ids, n)
	}
	plan = recipeStock{oak: 180}.plan(r)
	ids, n = plan.inputs(plan.maximum())
	if plan.maximum() != 90 || n != 64 || ids[0] != oak || ids[1] != oak {
		t.Fatalf("default cap %v x %d", ids, n)
	}
	small := ItemStack{ID: oak, Count: 4, Limits: ItemLimits{MaxStackSize: 4}}
	inputs := []ItemStack{small.withCount(1), small}
	if bookGridAmount(inputs, 10, true, true) != 0 || bookGridAmount(inputs, 10, true, false) != 0 {
		t.Fatal("full stack accepted a repeat")
	}
	inputs[1] = small.withCount(3)
	if bookGridAmount(inputs, 10, true, true) != 10 || bookGridAmount(inputs, 10, true, false) != 2 {
		t.Fatal("wrong repeat amount")
	}
}

func TestBookGridShapes(t *testing.T) {
	ids := [craftTableGrid]int32{1, 2, 3, 4, 5, 6, 7, 8, 9}
	for _, tc := range []struct {
		recipe string
		side   int
		want   [craftTableGrid]int32
	}{
		{"stick", 3, [9]int32{0, 1, 0, 0, 2}},
		{"oak_pressure_plate", 3, [9]int32{0, 0, 0, 1, 2}},
		{"wooden_pickaxe", 2, [9]int32{1, 2, 3, 4}},
		{"wooden_shovel", 2, [9]int32{1, 0, 2, 0}},
		{"oak_stairs", 2, [9]int32{1, 2, 3, 4}},
		{"paper", 2, [9]int32{1, 2, 3}},
		{"crafting_table", 3, [9]int32{1, 2, 0, 3, 4}},
	} {
		r, ok := data.RecipeByID(tc.recipe)
		if !ok {
			t.Fatal(tc.recipe)
		}
		if got := bookGridItems(r, tc.side, ids); got != tc.want {
			t.Errorf("%s grid %d got %v want %v", tc.recipe, tc.side, got, tc.want)
		}
	}
}

func TestBookMapCloningResults(t *testing.T) {
	var maps mapStore
	filled := ItemStack{ID: world.ItemIDs["filled_map"], Count: 3, MapID: 6, Name: "Chart"}
	blank := ItemStack{ID: world.ItemIDs["map"], Count: 5}
	for n := 1; n <= 8; n++ {
		for _, at := range []int{0, n} {
			var grid craftGrid
			for i := 0; i <= n; i++ {
				grid[i] = blank
			}
			grid[at] = filled
			got, recipe, ok := craftResult(grid, &maps)
			if !ok || recipe != "map_cloning" || got != filled.withCount(int32(n+1)) {
				t.Fatalf("map at %d, %d blanks returned %s x %d with map id %d", at, n, recipe, got.Count, got.MapID)
			}
		}
	}
	for _, g := range []craftGrid{{filled}, {filled, filled, blank}, {filled, blank, {ID: world.ItemIDs["dirt"], Count: 1}}} {
		if out, id, ok := craftResult(g, &maps); ok && id == "map_cloning" {
			t.Errorf("invalid clone x %d", out.Count)
		}
	}
}

func TestBookGridInteriorRows(t *testing.T) {
	padded := []string{"     ", " # # ", "     ", " # # ", "     "}
	if got := trimPattern(padded); len(got) != 3 || got[0] != "# #" || got[1] != "   " || got[2] != "# #" || padded[1] != " # # " {
		t.Fatalf("trimmed %q", got)
	}
	var maps mapStore
	shelves := 0
	for _, recipe := range data.Recipes {
		if recipe.Type != data.CraftingShaped || recipe.Group != "shelf" {
			continue
		}
		shelves++
		cells := bookRecipeInputs(recipe)
		if len(cells) != 9 {
			t.Fatalf("%s shape length %d", recipe.ID, len(cells))
		}
		var grid craftGrid
		var ids [craftTableGrid]int32
		for i, cell := range cells {
			if i/3 == 1 {
				if len(cell.Items) != 0 {
					t.Fatalf("%s filled gap", recipe.ID)
				}
				continue
			}
			id, ok := world.ItemID(cell.Items[0])
			if !ok {
				t.Fatal(recipe.ID)
			}
			ids[i] = id
			grid[i] = ItemStack{ID: id, Count: 1}
		}
		out, name, ok := craftResult(grid, &maps)
		if !ok || name != recipe.ID || out.Count != 6 || out.ID != world.ItemIDs[recipe.Result.Item] {
			t.Fatalf("%s assembled %s x %d", recipe.ID, name, out.Count)
		}
		small := bookGridItems(recipe, 2, ids)
		if small[0] == 0 || small[1] == 0 || small[2] == 0 || small[3] != 0 {
			t.Errorf("%s player cells %v", recipe.ID, small)
		}
		copy(grid[3:6], grid[6:])
		clear(grid[6:])
		if _, name, ok := craftResult(grid, &maps); ok && name == recipe.ID {
			t.Errorf("%s matched without gap", name)
		}
	}
	if shelves != 12 {
		t.Fatalf("tested %d shelf patterns", shelves)
	}
}
