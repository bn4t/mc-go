//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

var recipeQuantityPlanks = [2]string{"minecraft:oak_planks", "minecraft:birch_planks"}

func TestRecipeBookPlacementQuantityParity(t *testing.T) {
	type placement struct {
		makeAll        bool
		count          int32
		lastIngredient int
		remaining      [2]int32
	}
	lanes := []struct {
		label, name string
		x           int32
		supply      [2]int32
		placements  []placement
	}{
		{"repeat-normal", "RecipeRepeat", 7, [2]int32{20, 0}, []placement{
			{false, 1, 0, [2]int32{16, 0}},
			{false, 2, 0, [2]int32{12, 0}},
			{false, 3, 0, [2]int32{8, 0}},
		}},
		{"mixed-make-all", "RecipeMix", 1, [2]int32{13, 7}, []placement{
			{true, 4, 1, [2]int32{1, 3}},
		}},
	}
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(lanes[0].name, lanes[1].name)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			for _, lane := range lanes {
				s.SetOpLevel(lane.name, 4)
			}
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, lane := range lanes {
			t.Run(endpoint.name+"/"+lane.label, func(t *testing.T) {
				name, x := lane.name, lane.x
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				actor := compactSaveOpen(t, ctx, endpoint.addr, 776, name)
				command := prepareRecipeQuantityTable(t, ctx, actor, x)
				display := unlockRecipeQuantityTable(t, ctx, actor, &command)

				var initial [36]noteUseStack
				for slot, count := range lane.supply {
					if count == 0 {
						continue
					}
					item := recipeQuantityPlanks[slot]
					give := fmt.Sprintf("item replace entity @s hotbar.%d with %s %d", slot, item, count)
					movingBorderReply(t, command.command(give), "commands.item.entity.set.success.single")
					initial[slot] = noteUseStack{Item: item, Count: count}
				}
				if inv := recipeQuantityPlayerInventory(t, ctx, actor, 501); inv != initial {
					t.Fatalf("starting typed inventory = %v, want %v", inv, initial)
				}

				d := &clickDriver{t: t, name: name, win: -1, snap: clickSnap{carried: "-", menu: map[int32]string{}, p0: map[int32]string{}}}
				var events []string
				var ack, menu int32
				observe := func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlayBlockChangedAck:
						got, err := r.VarInt()
						if err != nil || r.Remaining() != 0 {
							t.Fatalf("bad crafting-table ACK %x", p.Data)
						}
						ack = got
					case server.IDPlayOpenScreen:
						_, a := r.VarInt()
						kind, b := r.VarInt()
						if a != nil || b != nil {
							t.Fatalf("bad crafting screen packet %x", p.Data)
						}
						menu = kind
					case server.IDPlayContainerContent, server.IDPlayContainerSlot:
						window, a := r.VarInt()
						state, b := r.VarInt()
						if a != nil || b != nil {
							t.Fatalf("invalid crafting packet %#x %x", p.ID, p.Data)
						}
						if window != d.win {
							return
						}
						var label string
						if p.ID == server.IDPlayContainerContent {
							count, err := r.VarInt()
							if err != nil || count != 46 {
								t.Fatalf("crafting screen contents have %d slots, want 46: %v", count, err)
							}
							label = "contents"
						} else {
							slot, err := r.Short()
							if err != nil {
								t.Fatalf("missing crafting slot index %x", p.Data)
							}
							label = fmt.Sprintf("slot %d", slot)
						}
						events = append(events, fmt.Sprintf("%s state=%d", label, state))
					case server.IDPlayContainerClose:
						t.Fatalf("crafting screen closed unexpectedly: %x", p.Data)
					case server.IDPlaySetCarriedItem:
					default:
						return
					}
					d.foldPkts([]usePkt{{id: p.ID, data: p.Data}})
				}

				const openSequence = 810
				var use protocol.Buffer
				use.VarInt(0)
				use.Position(x, 162, 8)
				use.VarInt(1)
				use.Float(.5)
				use.Float(1)
				use.Float(.5)
				use.Bool(false)
				use.Bool(false)
				use.VarInt(openSequence)
				if err := actor.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
					t.Fatal(err)
				}
				waitNoteUsePacket(t, ctx, actor, "crafting table ACK and active contents", func(p conformance.Packet) bool {
					observe(p)
					return d.win > 0 && ack == openSequence && len(d.snap.menu) == 46
				})
				noteUseFence(t, ctx, actor, "recipe-quantity-open", observe)
				if menu != 12 || d.snap.carried != "-" {
					t.Fatalf("crafting setup screen=%d active=%d slots=%v cursor=%s", menu, d.win, d.snap.menu, d.snap.carried)
				}
				checkRecipeQuantityInventory(t, d, initial)

				for slot := int32(0); slot < 10; slot++ {
					if d.snap.menu[slot] != "-" {
						t.Fatalf("crafting setup slot %d contains %s", slot, d.snap.menu[slot])
					}
				}

				window := d.win
				for i, trial := range lane.placements {
					startState := d.state
					events = nil
					var place protocol.Buffer
					place.VarInt(window)
					place.VarInt(display)
					place.Bool(trial.makeAll)
					if err := actor.SendPacket(server.IDPlayPlaceRecipeSB, place.Bytes()); err != nil {
						t.Fatal(err)
					}
					from, to := waitNotePlaybackTicks(t, ctx, actor, 4, observe)
					noteUseFence(t, ctx, actor, fmt.Sprintf("recipe-quantity-after-%d", i), observe)
					inventory := recipeQuantityPlayerInventory(t, ctx, actor, int32(502+i))
					var grid [9]string
					for j := range grid {
						grid[j] = d.snap.menu[int32(j+1)]
					}
					t.Logf("%s step=%d make_all=%t display=%d window=%d state=%d->%d world=%d->%d grid=%v live_slots=%v result=%s cursor=%s packets=%v",
						lane.label, i+1, trial.makeAll, display, window, startState, d.state, from, to, grid, inventory, d.snap.menu[0], d.snap.carried, events)
					if d.win != window || d.snap.menu[0] != recipeQuantityStack("minecraft:crafting_table", 1) ||
						d.snap.carried != "-" || len(events) == 0 {
						t.Fatal("missing active crafting recipe, result, cursor or menu update")
					}

					oak := recipeQuantityStack(recipeQuantityPlanks[0], trial.count)
					last := recipeQuantityStack(recipeQuantityPlanks[trial.lastIngredient], trial.count)
					// Vanilla visits the ingredients in an order that differs
					// between runs, so the odd plank can land in any cell.
					filled := []string{grid[0], grid[1], grid[3], grid[4]}
					wantFilled := []string{oak, oak, oak, last}
					slices.Sort(filled)
					slices.Sort(wantFilled)
					empty := grid[2] + grid[5] + grid[6] + grid[7] + grid[8]
					if !slices.Equal(filled, wantFilled) || empty != "-----" {
						t.Errorf("step %d grid = %v, want %v in the first two rows and columns", i+1, grid, wantFilled)
					}
					var wantInventory [36]noteUseStack
					for slot, count := range trial.remaining {
						if count > 0 {
							wantInventory[slot] = noteUseStack{Item: recipeQuantityPlanks[slot], Count: count}
						}
					}
					if inventory != wantInventory {
						t.Errorf("step %d typed inventory = %v, want %v", i+1, inventory, wantInventory)
					}
					checkRecipeQuantityInventory(t, d, inventory)
				}
			})
		}
	}
}

func prepareRecipeQuantityTable(t *testing.T, ctx context.Context, actor *conformance.PlayClient, x int32) movingBorderDriver {
	t.Helper()
	command := movingBorderDriver{t: t, ctx: ctx, client: actor}
	floor := fmt.Sprintf("fill %d 161 5 %d 161 12 minecraft:dirt", x-1, x+1)
	movingBorderReply(t, command.command(floor), "commands.fill.success")
	placeNoteUsePlayer(t, ctx, actor, [3]float64{float64(x) + .5, 162, 9.5})
	table := fmt.Sprintf("%d 162 8", x)
	movingBorderReply(t, command.command("setblock "+table+" minecraft:crafting_table"), "commands.setblock.success")
	noteUseCondition(t, &command, "if block "+table+" minecraft:crafting_table if entity @s[gamemode=survival]")
	return command
}

func unlockRecipeQuantityTable(t *testing.T, ctx context.Context, actor *conformance.PlayClient, command *movingBorderDriver) int32 {
	t.Helper()
	// Its built-in root advancement can already know this recipe.
	// Force a single, targeted Add publication before giving any planks.
	command.command("recipe take @s minecraft:crafting_table")
	if err := actor.Command("recipe give @s minecraft:crafting_table"); err != nil {
		t.Fatal(err)
	}
	const knownCraftingTableDisplay = 318
	display := int32(-1)
	var reply []conformance.Packet
	noteUseFence(t, ctx, actor, "recipe-quantity-display", func(p conformance.Packet) {
		reply = append(reply, p)
		if p.ID != server.IDPlayRecipeBookAdd {
			return
		}
		r := protocol.NewPacketReader(p.Data)
		count, a := r.VarInt()
		id, b := r.VarInt()
		if a != nil || b != nil || count != 1 || id != knownCraftingTableDisplay || display >= 0 || r.Remaining() == 0 {
			t.Fatalf("unexpected single-recipe unlock body %x", p.Data)
		}
		display = id
	})
	movingBorderReply(t, reply, "commands.recipe.give.success.single")
	if display < 0 {
		t.Fatal("targeted Recipe Book Add never advertised the recipe")
	}
	return display
}

func recipeQuantityPlayerInventory(t *testing.T, ctx context.Context, actor *conformance.PlayClient, tx int32) [36]noteUseStack {
	t.Helper()
	return readRecipeQuantityInventory(t, queryCakeParityTag(t, ctx, actor, tx, actor.EntityID))
}

func readRecipeQuantityInventory(t *testing.T, tag map[string]any) [36]noteUseStack {
	t.Helper()
	if tag["SelectedItemSlot"] != int32(0) {
		t.Fatalf("unexpected actor selected slot %#v", tag["SelectedItemSlot"])
	}
	var inventory [36]noteUseStack
	if tag["Inventory"] == nil {
		return inventory
	}
	list, ok := tag["Inventory"].(nbt.List)
	if !ok || (len(list.Items) != 0 && list.Elem != nbt.TagCompound) {
		t.Fatalf("invalid player inventory %#v", tag["Inventory"])
	}
	for _, value := range list.Items {
		item, ok := value.(map[string]any)
		slot, slotOK := item["Slot"].(int8)
		id, idOK := item["id"].(string)
		count, countOK := item["count"].(int32)
		if item["count"] == nil {
			count, countOK = 1, true
		}
		if !ok || !slotOK || slot < 0 || int(slot) >= len(inventory) || !idOK || !countOK ||
			count <= 0 || count > 64 || !slices.Contains(recipeQuantityPlanks[:], id) || inventory[slot].Count != 0 {
			t.Fatalf("invalid typed player stack %#v", value)
		}
		inventory[slot] = noteUseStack{Item: id, Count: count}
	}
	return inventory
}

func checkRecipeQuantityInventory(t *testing.T, d *clickDriver, inventory [36]noteUseStack) {
	t.Helper()
	for i, item := range inventory {
		slot := int32(i + 1)
		if i < 9 {
			slot = int32(i + 37)
		}
		want := "-"
		if item.Count > 0 {
			want = recipeQuantityStack(item.Item, item.Count)
		}
		if got := d.snap.menu[slot]; got != want {
			t.Fatalf("menu slot %d = %q, live inventory slot %d = %q", slot, got, i, want)
		}
	}
}

func recipeQuantityStack(item string, count int32) string {
	return stackKey(server.ItemStack{ID: world.ItemIDs[strings.TrimPrefix(item, "minecraft:")], Count: count})
}
