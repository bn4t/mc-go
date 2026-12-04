//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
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

// TestRecipeBookShiftPlacementParity checks a normal and a shift recipe-book click
// on the same active crafting table.
func TestRecipeBookShiftPlacementParity(t *testing.T) {
	const name = "RecipeShift"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(name)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(name, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, name)
			command := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, command.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, actor, [3]float64{7.5, 162, 9.5})
			movingBorderReply(t, command.command("setblock 7 162 8 minecraft:crafting_table"), "commands.setblock.success")
			noteUseCondition(t, &command, "if block 7 162 8 minecraft:crafting_table if entity @s[gamemode=survival]")

			// Its built-in root advancement can already know this recipe.
			// Force a single, targeted Add publication before giving any planks.
			command.command("recipe take @s minecraft:crafting_table")
			if err := actor.Command("recipe give @s minecraft:crafting_table"); err != nil {
				t.Fatal(err)
			}
			const knownCraftingTableDisplay = 318
			display := int32(-1)
			var reply []conformance.Packet
			noteUseFence(t, ctx, actor, "recipe-shift-display", func(p conformance.Packet) {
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

			movingBorderReply(t, command.command("item replace entity @s hotbar.0 with minecraft:oak_planks 20"),
				"commands.item.entity.set.success.single")
			wantHands := [2]noteUseStack{{Item: "minecraft:oak_planks", Count: 20}}
			if hands := queryNoteUseHands(t, ctx, actor, 501); hands != wantHands {
				t.Fatalf("starting selected stack=%v, want %v", hands, wantHands)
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
			use.Position(7, 162, 8)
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
			noteUseFence(t, ctx, actor, "recipe-shift-open", observe)
			stack := func(item string, count int32) string {
				return stackKey(server.ItemStack{ID: world.ItemIDs[item], Count: count})
			}
			if menu != 12 || d.snap.menu[37] != stack("oak_planks", 20) || d.snap.carried != "-" {
				t.Fatalf("crafting setup screen=%d active=%d slots=%v cursor=%s", menu, d.win, d.snap.menu, d.snap.carried)
			}
			for slot := int32(0); slot < 10; slot++ {
				if d.snap.menu[slot] != "-" {
					t.Fatalf("crafting setup slot %d contains %s", slot, d.snap.menu[slot])
				}
			}

			plankPrefix := fmt.Sprintf("%d#", world.ItemIDs["oak_planks"])
			plankCount := func(item string) int32 {
				if item == "-" {
					return 0
				}
				value, found := strings.CutPrefix(item, plankPrefix)
				count, err := strconv.Atoi(value)
				if !found || err != nil || count <= 0 || count > 20 {
					t.Fatalf("unexpected crafting ingredient %q", item)
				}
				return int32(count)
			}

			window := d.win
			for i, lane := range []struct {
				name    string
				makeAll bool
				count   int32
			}{
				{name: "ordinary", count: 1},
				{name: "shift", makeAll: true, count: 5},
			} {
				startState := d.state
				events = nil
				var place protocol.Buffer
				place.VarInt(window)
				place.VarInt(display)
				place.Bool(lane.makeAll)
				if err := actor.SendPacket(server.IDPlayPlaceRecipeSB, place.Bytes()); err != nil {
					t.Fatal(err)
				}
				from, to := waitNotePlaybackTicks(t, ctx, actor, 4, observe)
				noteUseFence(t, ctx, actor, fmt.Sprintf("recipe-shift-after-%d", i), observe)
				livePlanks := recipeShiftPlayerPlanks(t, ctx, actor, int32(502+i))

				var grid [9]int32
				var gridPlanks int32
				for j := range grid {
					grid[j] = plankCount(d.snap.menu[int32(j+1)])
					gridPlanks += grid[j]
				}
				var menuPlanks int32
				for slot := int32(10); slot < 46; slot++ {
					menuPlanks += plankCount(d.snap.menu[slot])
				}
				t.Logf("%s display=%d window=%d state=%d->%d world=%d->%d grid=%v grid_planks=%d menu_planks=%d live_inventory_planks=%d result=%s cursor=%s packets=%v",
					lane.name, display, window, startState, d.state, from, to, grid, gridPlanks,
					menuPlanks, livePlanks, d.snap.menu[0], d.snap.carried, events)
				n := lane.count
				wantGrid := [9]int32{n, n, 0, n, n, 0, 0, 0, 0}
				if d.win != window || len(events) == 0 || grid != wantGrid {
					t.Fatalf("%s active window=%d grid=%v, want window %d and grid %v backed by live packets",
						lane.name, d.win, grid, window, wantGrid)
				}
				wantInventory := int32(20) - 4*n
				if livePlanks != wantInventory || menuPlanks != livePlanks || livePlanks+gridPlanks != 20 ||
					d.snap.menu[0] != stack("crafting_table", 1) || d.snap.carried != "-" {
					t.Fatalf("%s grid=%d projection=%d live inventory=%d result=%s cursor=%s, want grid=%d inventory=%d one table and empty cursor",
						lane.name, gridPlanks, menuPlanks, livePlanks, d.snap.menu[0], d.snap.carried, 4*n, wantInventory)
				}
			}
		})
	}
}

func recipeShiftPlayerPlanks(t *testing.T, ctx context.Context, actor *conformance.PlayClient, tx int32) int32 {
	t.Helper()
	tag := queryCakeParityTag(t, ctx, actor, tx, actor.EntityID)
	value := tag["Inventory"]
	if value == nil {
		return 0
	}
	list, ok := value.(nbt.List)
	if !ok || len(list.Items) > 1 || (len(list.Items) != 0 && list.Elem != nbt.TagCompound) {
		t.Fatalf("invalid recipe inventory tag %#v", value)
	}
	if len(list.Items) == 0 {
		return 0
	}
	item, ok := list.Items[0].(map[string]any)
	count, hasCount := item["count"].(int32)
	if !hasCount && item["count"] == nil {
		count, hasCount = 1, true
	}
	if !ok || !hasCount || item["id"] != "minecraft:oak_planks" || count <= 0 || count > 20 {
		t.Fatalf("invalid recipe inventory stack %#v", list.Items[0])
	}
	return count
}
