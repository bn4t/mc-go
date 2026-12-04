//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRecipeBookWindowZeroRejectionParity(t *testing.T) {
	lanes := []struct {
		label, name string
		occupied    bool
		makeAll     bool
		spare       bool
	}{
		{"normal-occupied-full", "GhostP0NormFull", true, false, false},
		{"normal-occupied-spare", "GhostP0NormOpen", true, false, true},
		{"shift-occupied-full", "GhostP0ShftFull", true, true, false},
		{"shift-occupied-spare", "GhostP0ShftOpen", true, true, true},
		{"shift-empty", "GhostP0Empty", false, true, true},
	}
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
			for _, name := range names {
				s.SetOpLevel(name, 4)
			}
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, lane := range lanes {
			t.Run(endpoint.name+"/"+lane.label, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				p := newRecipeGhostProbe(t, ctx, endpoint.addr, lane.name, 0)
				p.seed()
				command := func(cmd, reply, label string) {
					t.Helper()
					p.command(cmd)
					var replies []conformance.Packet
					noteUseFence(t, ctx, p.actor, "recipe-window-zero-"+label, func(packet conformance.Packet) {
						p.observe(packet)
						if packet.ID == server.IDPlaySystemChatCB {
							replies = append(replies, packet)
						}
					})
					movingBorderReply(t, replies, reply)
				}
				command("item replace entity @s weapon.offhand with minecraft:cobblestone 64",
					"commands.item.entity.set.success.single", "offhand")
				initial := [36]noteUseStack{{Item: "minecraft:oak_planks", Count: 3}}
				if lane.occupied {
					filled := len(initial)
					if lane.spare {
						filled--
					}
					for i := 1; i < filled; i++ {
						initial[i] = noteUseStack{Item: "minecraft:cobblestone", Count: 64}
					}
					command(fmt.Sprintf("give @s minecraft:cobblestone %d", 64*(filled-1)), "commands.give.success.single", "filler")
				}
				if got := recipeDisplacementInventory(t, ctx, p.actor, 701, p.observe); got != initial {
					t.Fatalf("initial typed storage=%v, want %v", got, initial)
				}
				click := func(state int32, slot int16, mode int32) {
					t.Helper()
					var b protocol.Buffer
					b.VarInt(0)
					b.VarInt(state)
					b.Short(slot)
					b.Byte(0)
					b.VarInt(mode)
					b.VarInt(0)
					b.Bool(false)
					p.send(server.IDPlayClickContainerSB, b.Bytes())
				}
				// Click a known empty grid slot with a stale revision and empty
				// cursor to request a complete window-zero view.
				p.full = false
				click((p.state+999)&32767, 1, 0)
				waitNoteUsePacket(t, ctx, p.actor, "fresh window-zero contents", func(packet conformance.Packet) bool {
					p.observe(packet)
					return p.full
				})
				p.fence("window-zero-full")
				p.checkEmptyGrid(4, 36)
				assertRecipeWindowZeroInventory(t, p, initial)

				stone := recipeDisplacementStack("minecraft:stone", 1)
				button := recipeDisplacementStack("minecraft:stone_button", 1)
				if lane.occupied {
					command("item replace entity @s player.cursor with minecraft:stone 1",
						"commands.item.entity.set.success.single", "stone")
					if p.cursor != stone {
						waitNoteUsePacket(t, ctx, p.actor, "typed stone cursor", func(packet conformance.Packet) bool {
							p.observe(packet)
							return p.cursor == stone
						})
					}
					// The cursor command's packet carries no revision. A stale
					// swap of hotbar.0 with itself requests a complete view
					// while retaining the live stone on the cursor.
					p.full = false
					click((p.state+999)&32767, 36, 2)
					waitNoteUsePacket(t, ctx, p.actor, "window-zero revision with the stone cursor", func(packet conformance.Packet) bool {
						p.observe(packet)
						return p.full && p.cursor == stone
					})
					p.fence("window-zero-stone-ready")
					assertRecipeWindowZeroInventory(t, p, initial)
					if p.cursor != stone || p.slots[0] != "-" || p.slots[4] != "-" {
						t.Fatalf("stale swap changed stone cursor or player grid: %s/%v", p.cursor, p.slots[:5])
					}
					state := p.state
					click(state, 4, 0)
					waitNoteUsePacket(t, ctx, p.actor, "placed stone in real player grid", func(packet conformance.Packet) bool {
						p.observe(packet)
						return p.state != state && p.slots[4] == stone
					})
					const noStoneCursor = "recipe-window-zero-stone-left-cursor"
					p.command(fmt.Sprintf("execute unless items entity @s player.cursor minecraft:stone run tellraw @s %q", noStoneCursor))
					var cursorCleared bool
					noteUseFence(t, ctx, p.actor, "recipe-window-zero-placed", func(packet conformance.Packet) {
						p.observe(packet)
						cursorCleared = cursorCleared || compactSaveLiteralToken(packet, noStoneCursor)
					})
					if !cursorCleared || p.cursor != "-" && p.cursor != stone || p.slots[0] != button || p.slots[4] != stone {
						t.Fatalf("stone grid witness cursor=%s cleared=%v result=%s grid=%v", p.cursor, cursorCleared, p.slots[0], p.slots[1:5])
					}
					for _, slot := range p.slots[1:4] {
						if slot != "-" {
							t.Fatalf("unexpected grid input before recipe request: %v", p.slots[1:5])
						}
					}
					p.cursor = "-"
					if got := recipeDisplacementInventory(t, ctx, p.actor, 702, p.observe); got != initial {
						t.Fatalf("stone click altered typed storage from %v to %v", initial, got)
					}
				}

				p.fence("window-zero-before-request")
				state := p.state
				p.events = nil
				var place protocol.Buffer
				place.VarInt(0)
				place.VarInt(p.display)
				place.Bool(lane.makeAll)
				p.send(server.IDPlayPlaceRecipeSB, place.Bytes())
				from, to := waitNotePlaybackTicks(t, ctx, p.actor, 4, p.observe)
				inventory := recipeDisplacementInventory(t, ctx, p.actor, 703, p.observe)
				p.events = append(p.events, "owner-tag transaction=703")
				p.fence("window-zero-after-request")
				t.Logf("make_all=%v occupied=%v spare=%v revision=%d->%d world=%d->%d result=%s grid=%v cursor=%s inventory=%v packets=%v",
					lane.makeAll, lane.occupied, lane.spare, state, p.state, from, to, p.slots[0], p.slots[1:5], p.cursor, inventory, p.events)
				assertRecipeWindowZeroInventory(t, p, inventory)
				if p.cursor != "-" {
					t.Fatalf("recipe request changed the cursor to %s", p.cursor)
				}
				wantInventory := initial
				wantGrid := [5]string{"-", "-", "-", "-", "-"} // Result followed by four inputs.
				var wantEvents []string
				slot := func(index int, stack string) {
					state = (state + 1) & 32767
					wantEvents = append(wantEvents, fmt.Sprintf("slot window=0 revision=%d slot=%d stack=%s", state, index, stack))
				}
				if lane.occupied && !lane.spare {
					wantGrid[0], wantGrid[4] = button, stone
				} else {
					for preview := range 4 {
						stack := "-"
						if lane.occupied && preview < 3 {
							stack = button
						}
						slot(0, stack)
					}
					wantEvents = append(wantEvents, p.expectedGhostEvent())
					if lane.occupied {
						slot(4, "-")
						slot(35, stone)
						wantInventory[35] = noteUseStack{Item: "minecraft:stone", Count: 1}
					}
				}
				wantEvents = append(wantEvents, "owner-tag transaction=703")
				if !slices.Equal(p.events, wantEvents) || p.state != state {
					t.Errorf("recipe rejection revision=%d packets=%v, want revision=%d packets=%v", p.state, p.events, state, wantEvents)
				}
				if gotGrid := [5]string(p.slots[:5]); gotGrid != wantGrid || inventory != wantInventory {
					t.Fatalf("recipe rejection result/grid=%v inventory=%v, want %v and %v", gotGrid, inventory, wantGrid, wantInventory)
				}
			})
		}
	}
}

func assertRecipeWindowZeroInventory(t *testing.T, p *recipeGhostProbe, inventory [36]noteUseStack) {
	t.Helper()
	for i, stack := range inventory {
		slot := i
		if i < 9 {
			slot += 36
		}
		want := "-"
		if stack.Count > 0 {
			want = recipeDisplacementStack(stack.Item, stack.Count)
		}
		if p.slots[slot] != want {
			t.Fatalf("window-zero slot %d=%s, typed stock slot %d=%s", slot, p.slots[slot], i, want)
		}
	}
}
