//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

var recipeDisplacementItems = [4]string{"minecraft:oak_planks", "minecraft:birch_planks", "minecraft:stone", "minecraft:cobblestone"}

type recipeDisplacementEvent struct {
	id, window, state int32
	slot              int16
	stack             string
}

type recipeDisplacementLane struct {
	label, name string
	x           int32
	empty       int
	planks      [2]int32
	makeAll     bool
}

func TestRecipeBookDisplacementParity(t *testing.T) {
	testRecipeBookDisplacement(t, false, []recipeDisplacementLane{
		{"full-storage", "RecipeBlock", 7, 0, [2]int32{23, 5}, true},
		{"spare-slot", "RecipeSpace", 1, 1, [2]int32{23, 5}, true},
		{"full-single-variant", "RecipeOneType", 12, 0, [2]int32{20, 0}, true},
	})
}

func TestRecipeBookInsufficientDisplacementParity(t *testing.T) {
	testRecipeBookDisplacement(t, true, []recipeDisplacementLane{
		{"normal-full", "GhostFullNorm", 1, 0, [2]int32{3, 0}, false},
		{"normal-spare", "GhostSpareNorm", 5, 1, [2]int32{3, 0}, false},
		{"shift-full", "GhostFullShift", 9, 0, [2]int32{3, 0}, true},
		{"shift-spare", "GhostSpareShift", 13, 1, [2]int32{3, 0}, true},
	})
}

func testRecipeBookDisplacement(t *testing.T, insufficient bool, lanes []recipeDisplacementLane) {
	t.Helper()
	names := make([]string, 0, len(lanes))
	for _, lane := range lanes {
		names = append(names, lane.name)
	}
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(names...)},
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
				command := movingBorderDriver{t: t, ctx: ctx, client: actor}
				floor := fmt.Sprintf("fill %d 161 5 %d 161 12 minecraft:dirt", x-1, x+1)
				movingBorderReply(t, command.command(floor), "commands.fill.success")
				placeNoteUsePlayer(t, ctx, actor, [3]float64{float64(x) + .5, 162, 9.5})
				table := fmt.Sprintf("%d 162 8", x)
				movingBorderReply(t, command.command("setblock "+table+" minecraft:crafting_table"), "commands.setblock.success")
				noteUseCondition(t, &command, "if block "+table+" minecraft:crafting_table if entity @s[gamemode=survival]")

				// Its built-in root advancement can already know this recipe.
				// Force a single, targeted Add publication before giving any planks.
				command.command("recipe take @s minecraft:crafting_table")
				if err := actor.Command("recipe give @s minecraft:crafting_table"); err != nil {
					t.Fatal(err)
				}
				const knownCraftingTableDisplay = 318
				displayBody := recipeGhostCraftingTableDisplay()
				display := int32(-1)
				var reply []conformance.Packet
				noteUseFence(t, ctx, actor, "recipe-return-display", func(p conformance.Packet) {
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
					if body, err := r.Read(len(displayBody)); err != nil || !bytes.Equal(body, displayBody) {
						t.Fatalf("unexpected granted Crafting Table display %x: %v", body, err)
					}
					display = id
				})
				movingBorderReply(t, reply, "commands.recipe.give.success.single")
				if display < 0 {
					t.Fatal("targeted Recipe Book Add never advertised the recipe")
				}

				var sourceSlots [2]noteUseStack
				fillerSlots := 36 - lane.empty
				for i, count := range lane.planks {
					if count == 0 {
						continue
					}
					item := recipeDisplacementItems[i]
					put := fmt.Sprintf("item replace entity @s inventory.%d with %s %d", i, item, count)
					movingBorderReply(t, command.command(put), "commands.item.entity.set.success.single")
					sourceSlots[i] = noteUseStack{Item: item, Count: count}
					fillerSlots--
				}
				offhand := "item replace entity @s weapon.offhand with minecraft:cobblestone 64"
				movingBorderReply(t, command.command(offhand), "commands.item.entity.set.success.single")
				filler := int32(64 * fillerSlots)
				give := fmt.Sprintf("give @s minecraft:cobblestone %d", filler)
				movingBorderReply(t, command.command(give), "commands.give.success.single")
				initial := recipeDisplacementInventory(t, ctx, actor, 501, nil)
				cobble := noteUseStack{Item: "minecraft:cobblestone", Count: 64}
				var wantInitial [36]noteUseStack
				for i := 0; i < len(wantInitial)-lane.empty; i++ {
					wantInitial[i] = cobble
				}
				for i, item := range sourceSlots {
					if item.Count > 0 {
						wantInitial[9+i] = item
					}
				}
				if initial != wantInitial {
					t.Fatalf("unexpected stock with %d spare slots: got %v, want %v", lane.empty, initial, wantInitial)
				}

				d := &clickDriver{t: t, name: name, win: -1, snap: clickSnap{carried: "-", menu: map[int32]string{}, p0: map[int32]string{}}}
				var events []recipeDisplacementEvent
				var ack, menu int32
				observe := func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					event := recipeDisplacementEvent{id: p.ID}
					switch p.ID {
					case server.IDPlayBlockChangedAck:
						got, err := r.VarInt()
						if err != nil || r.Remaining() != 0 {
							t.Fatalf("bad crafting-table ACK %x", p.Data)
						}
						ack = got
						return
					case server.IDPlayOpenScreen:
						window, a := r.VarInt()
						kind, b := r.VarInt()
						if a != nil || b != nil || window <= 0 || d.win >= 0 {
							t.Fatalf("bad crafting screen packet %x", p.Data)
						}
						menu = kind
					case server.IDPlayContainerContent, server.IDPlayContainerSlot:
						window, a := r.VarInt()
						state, b := r.VarInt()
						if a != nil || b != nil {
							t.Fatalf("invalid crafting packet %#x %x", p.ID, p.Data)
						}
						event.window, event.state = window, state
						if p.ID == server.IDPlayContainerContent {
							count, err := r.VarInt()
							if err != nil || count != 46 {
								t.Fatalf("crafting or player contents have %d slots, want 46: %v", count, err)
							}
						} else {
							slot, a := r.Short()
							stack, b := readSlotBB(r)
							if a != nil || b != nil || r.Remaining() != 0 {
								t.Fatalf("invalid crafting slot %x: %v/%v", p.Data, a, b)
							}
							event.slot, event.stack = slot, stackKey(stack)
						}
					case server.IDPlayContainerClose:
						t.Fatalf("crafting screen closed unexpectedly: %x", p.Data)
					case 0x3f: // Protocol 776 Place Ghost Recipe.
						window, err := r.VarInt()
						if err != nil || window != d.win {
							t.Fatalf("bad recipe ghost address %x for window %d", p.Data, d.win)
						}
						event.window, event.stack = window, fmt.Sprintf("%x", p.Data)
					case server.IDPlaySetCarriedItem, server.IDPlaySetPlayerInventory,
						server.IDPlayContainerProperty, server.IDPlayTagQueryCB:
					default:
						return
					}
					events = append(events, event)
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
				noteUseFence(t, ctx, actor, "recipe-return-open", observe)
				if menu != 12 || d.snap.carried != "-" {
					t.Fatalf("crafting setup screen=%d active=%d slots=%v cursor=%s", menu, d.win, d.snap.menu, d.snap.carried)
				}
				checkRecipeDisplacementInventory(t, d, initial)

				for slot := int32(0); slot < 10; slot++ {
					if d.snap.menu[slot] != "-" {
						t.Fatalf("crafting setup slot %d contains %s", slot, d.snap.menu[slot])
					}
				}

				stone := recipeDisplacementStack("minecraft:stone", 1)
				if err := actor.Command("item replace entity @s player.cursor with minecraft:stone 1"); err != nil {
					t.Fatal(err)
				}
				reply = nil
				noteUseFence(t, ctx, actor, "recipe-return-cursor", func(p conformance.Packet) {
					observe(p)
					if p.ID == server.IDPlaySystemChatCB {
						reply = append(reply, p)
					}
				})
				movingBorderReply(t, reply, "commands.item.entity.set.success.single")
				if d.snap.carried != stone {
					waitNoteUsePacket(t, ctx, actor, "typed stone cursor receipt", func(p conformance.Packet) bool {
						observe(p)
						return d.snap.carried == stone
					})
				}

				window, state := d.win, d.state
				var click protocol.Buffer
				click.VarInt(window)
				click.VarInt(state)
				click.Short(9)
				click.Byte(0)
				click.VarInt(0)
				click.VarInt(0)   // No changed-slot predictions.
				click.Bool(false) // The whole one-stone cursor should move.
				if err := actor.SendPacket(server.IDPlayClickContainerSB, click.Bytes()); err != nil {
					t.Fatal(err)
				}
				waitNoteUsePacket(t, ctx, actor, "fresh grid slot 9 with the placed stone", func(p conformance.Packet) bool {
					observe(p)
					return d.state != state && d.snap.menu[9] == stone
				})
				const emptyToken = "recipe-return-stone-left-cursor"
				if err := actor.Command(fmt.Sprintf("execute unless items entity @s player.cursor minecraft:stone run tellraw @s %q", emptyToken)); err != nil {
					t.Fatal(err)
				}
				var stoneCleared bool
				noteUseFence(t, ctx, actor, "recipe-return-put", func(p conformance.Packet) {
					observe(p)
					stoneCleared = stoneCleared || compactSaveLiteralToken(p, emptyToken)
				})
				if !stoneCleared || (d.snap.carried != "-" && d.snap.carried != stone) {
					t.Fatalf("stone placement has no matching cursor clear, witness=%v cursor=%s", stoneCleared, d.snap.carried)
				}
				// The correct empty prediction can suppress a cursor packet.
				// The exact stone receipt and independent absence prove the move.
				d.snap.carried = "-"
				stoneButton := recipeDisplacementStack("minecraft:stone_button", 1)
				if d.snap.menu[0] != stoneButton {
					t.Fatalf("stone in slot 9 produced result %s, want %s", d.snap.menu[0], stoneButton)
				}
				for slot := int32(1); slot < 9; slot++ {
					if d.snap.menu[slot] != "-" {
						t.Fatalf("stone setup unexpectedly changed slot %d to %s", slot, d.snap.menu[slot])
					}
				}
				if inv := recipeDisplacementInventory(t, ctx, actor, 502, observe); inv != initial {
					t.Fatalf("stone setup changed typed storage from %v to %v", initial, inv)
				}

				noteUseFence(t, ctx, actor, "recipe-return-before", observe)
				state, events = d.state, nil
				var place protocol.Buffer
				place.VarInt(window)
				place.VarInt(display)
				place.Bool(lane.makeAll)
				if err := actor.SendPacket(server.IDPlayPlaceRecipeSB, place.Bytes()); err != nil {
					t.Fatal(err)
				}
				from, to := waitNotePlaybackTicks(t, ctx, actor, 4, observe)
				inventory := recipeDisplacementInventory(t, ctx, actor, 503, observe)
				noteUseFence(t, ctx, actor, "recipe-return-after", observe)
				playerCounts := checkRecipeDisplacementInventory(t, d, inventory)

				var ingredientIDs [4]string
				for i, item := range recipeDisplacementItems {
					ingredientIDs[i] = strconv.Itoa(int(world.ItemIDs[strings.TrimPrefix(item, "minecraft:")]))
				}
				var grid [9]string
				var gridCounts [4]int32
				for j := range grid {
					grid[j] = d.snap.menu[int32(j+1)]
					if grid[j] == "-" {
						continue
					}
					rawID, rawCount, ok := strings.Cut(grid[j], "#")
					kind := slices.Index(ingredientIDs[:], rawID)
					count, err := strconv.ParseInt(rawCount, 10, 32)
					if !ok || kind < 0 || err != nil || count <= 0 || count > 64 {
						t.Fatalf("invalid grid item in slot %d: %q", j+1, grid[j])
					}
					gridCounts[kind] += int32(count)
				}
				t.Logf("empty_before=%d display=%d window=%d state=%d->%d world=%d->%d grid=%v oak/birch/stone/filler_grid=%v inventory=%v result=%s cursor=%s packets=%+v",
					lane.empty, display, window, state, d.state, from, to, grid, gridCounts, playerCounts, d.snap.menu[0], d.snap.carried, events)
				if d.win != window || d.snap.carried != "-" {
					t.Fatalf("recipe placement changed active window or cursor: %d/%s", d.win, d.snap.carried)
				}
				for kind, count := range [4]int32{lane.planks[0], lane.planks[1], 1, filler} {
					if gridCounts[kind]+playerCounts[kind] != count {
						t.Fatalf("%s not conserved: grid %d + inventory %d, started with %d",
							recipeDisplacementItems[kind], gridCounts[kind], playerCounts[kind], count)
					}
				}

				wantSlots := []int16{0}
				if lane.empty == 0 {
					wantGrid := [9]string{"-", "-", "-", "-", "-", "-", "-", "-", stone}
					if d.snap.menu[0] != stoneButton || grid != wantGrid || inventory != initial {
						t.Fatalf("blocked placement changed grid, preview, or storage: %v/%s/%v", grid, d.snap.menu[0], inventory)
					}
				} else if insufficient {
					wantGrid := [9]string{"-", "-", "-", "-", "-", "-", "-", "-", "-"}
					wantInventory := initial
					wantInventory[35] = noteUseStack{Item: "minecraft:stone", Count: 1}
					if d.snap.menu[0] != "-" || grid != wantGrid || inventory != wantInventory {
						t.Fatalf("insufficient placement left grid=%v preview=%s inventory=%v, want empty grid and returned stone", grid, d.snap.menu[0], inventory)
					}
					wantSlots = append(wantSlots, 9, 36)
				} else {
					oak, birch := recipeDisplacementStack("minecraft:oak_planks", 5), recipeDisplacementStack("minecraft:birch_planks", 5)
					for i, item := range grid {
						shaped := i == 0 || i == 1 || i == 3 || i == 4
						if shaped && item != oak && item != birch || !shaped && item != "-" {
							t.Fatalf("unexpected recipe slot %d with a spare: %s", i+1, item)
						}
					}
					if d.snap.menu[0] != recipeDisplacementStack("minecraft:crafting_table", 1) {
						t.Fatalf("spare-slot placement result=%s", d.snap.menu[0])
					}
					wantInventory := initial
					for i, stock := range lane.planks {
						left := stock - gridCounts[i]
						wantInventory[9+i] = noteUseStack{}
						if left > 0 {
							wantInventory[9+i] = noteUseStack{Item: recipeDisplacementItems[i], Count: left}
						}
					}
					// The old grid item goes to the original spare slot,
					// even if withdrawing birch later vacates an earlier slot.
					wantInventory[35] = noteUseStack{Item: "minecraft:stone", Count: 1}
					if inventory != wantInventory {
						t.Fatalf("old grid return or ingredient withdrawals are incorrect: got %v, want %v", inventory, wantInventory)
					}
					wantSlots = append(wantSlots, 1, 2, 4, 5, 9, 10)
					if gridCounts[1] != 0 {
						wantSlots = append(wantSlots, 11)
					}
					wantSlots = append(wantSlots, 36)
				}
				wantEvents := make([]recipeDisplacementEvent, 0, len(wantSlots)+2)
				revision := state
				for _, slot := range wantSlots {
					revision = (revision + 1) & 32767
					wantEvents = append(wantEvents, recipeDisplacementEvent{server.IDPlayContainerSlot, window,
						revision, slot, d.snap.menu[int32(slot)]})
					if slot == 0 && insufficient && lane.empty > 0 {
						var ghost protocol.Buffer
						ghost.VarInt(window)
						ghost.Raw(displayBody)
						wantEvents = append(wantEvents, recipeDisplacementEvent{
							id: 0x3f, window: window, stack: fmt.Sprintf("%x", ghost.Bytes()),
						})
					}
				}
				wantEvents = append(wantEvents, recipeDisplacementEvent{id: server.IDPlayTagQueryCB})
				if !slices.Equal(events, wantEvents) || d.state != revision {
					t.Fatalf("placement revision=%d receipts=%+v, want revision=%d receipts=%+v", d.state, events, revision, wantEvents)
				}
			})
		}
	}
}

func recipeDisplacementInventory(t *testing.T, ctx context.Context, actor *conformance.PlayClient, tx int32, observe func(conformance.Packet)) [36]noteUseStack {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(actor.EntityID)
	if err := actor.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	packet := waitNoteUsePacket(t, ctx, actor, "typed recipe return stock", func(p conformance.Packet) bool {
		if observe != nil {
			observe(p)
		}
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	id, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	tag, ok := value.(map[string]any)
	if a != nil || b != nil || r.Len() != 0 || id != tx || !ok {
		t.Fatalf("invalid typed recipe stock transaction %d: %x", tx, packet.Data)
	}
	equipment, _ := tag["equipment"].(map[string]any)
	off, _ := equipment["offhand"].(map[string]any)
	if tag["SelectedItemSlot"] != int32(0) || off["id"] != "minecraft:cobblestone" || off["count"] != int32(64) {
		t.Fatalf("unexpected selected slot or offhand: %#v / %#v", tag["SelectedItemSlot"], off)
	}
	list, ok := tag["Inventory"].(nbt.List)
	if !ok || list.Elem != nbt.TagCompound {
		t.Fatalf("invalid player inventory %#v", tag["Inventory"])
	}
	var inventory [36]noteUseStack
	for _, value := range list.Items {
		item, ok := value.(map[string]any)
		slot, slotOK := item["Slot"].(int8)
		id, idOK := item["id"].(string)
		count, countOK := item["count"].(int32)
		if item["count"] == nil {
			count, countOK = 1, true
		}
		if !ok || !slotOK || slot < 0 || int(slot) >= len(inventory) || !idOK || !countOK ||
			count <= 0 || count > 64 || !slices.Contains(recipeDisplacementItems[:], id) || inventory[slot].Count != 0 {
			t.Fatalf("invalid typed player stack %#v", value)
		}
		inventory[slot] = noteUseStack{Item: id, Count: count}
	}
	return inventory
}

func checkRecipeDisplacementInventory(t *testing.T, d *clickDriver, inventory [36]noteUseStack) [4]int32 {
	t.Helper()
	var counts [4]int32
	for i, item := range inventory {
		slot := int32(i + 1)
		if i < 9 {
			slot = int32(i + 37)
		}
		want := "-"
		if item.Count > 0 {
			counts[slices.Index(recipeDisplacementItems[:], item.Item)] += item.Count
			want = recipeDisplacementStack(item.Item, item.Count)
		}
		if got := d.snap.menu[slot]; got != want {
			t.Fatalf("menu slot %d = %q, live inventory slot %d = %q", slot, got, i, want)
		}
	}
	return counts
}

func recipeDisplacementStack(item string, count int32) string {
	return stackKey(server.ItemStack{ID: world.ItemIDs[strings.TrimPrefix(item, "minecraft:")], Count: count})
}
