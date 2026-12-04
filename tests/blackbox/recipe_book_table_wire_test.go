//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestRecipeBookTablePlacementWireParity(t *testing.T) {
	const name = "RecipeWireTable"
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
			const x = 7
			command := prepareRecipeQuantityTable(t, ctx, actor, x)
			display := unlockRecipeQuantityTable(t, ctx, actor, &command)
			movingBorderReply(t, command.command("item replace entity @s hotbar.0 with minecraft:oak_planks 20"),
				"commands.item.entity.set.success.single")
			initial := recipeTableInventory(20)
			if got := recipeQuantityPlayerInventory(t, ctx, actor, 600); got != initial {
				t.Fatalf("starting typed inventory=%v, want %v", got, initial)
			}

			d := &clickDriver{t: t, name: name, win: -1,
				snap: clickSnap{carried: "-", menu: map[int32]string{}, p0: map[int32]string{}}}
			wire := recipeTableWire{t: t, ctx: ctx, actor: actor, driver: d, display: display}
			const sequence = 810
			var use protocol.Buffer
			use.VarInt(0)
			use.Position(x, 162, 8)
			use.VarInt(1)
			use.Float(.5)
			use.Float(1)
			use.Float(.5)
			use.Bool(false)
			use.Bool(false)
			use.VarInt(sequence)
			wire.send(server.IDPlayUseItemOnSB, use.Bytes())
			waitNoteUsePacket(t, ctx, actor, "actual crafting table and use ACK", func(p conformance.Packet) bool {
				wire.observe(p)
				return d.win > 0 && wire.ack == sequence && len(d.snap.menu) == 46
			})
			wire.fence("open")
			checkRecipeQuantityInventory(t, d, initial)
			for slot := int32(0); slot < 10; slot++ {
				if d.snap.menu[slot] != "-" || d.snap.carried != "-" {
					t.Fatalf("initial nonempty grid or cursor: slot %d=%s cursor=%s", slot, d.snap.menu[slot], d.snap.carried)
				}
			}

			result := recipeTableSlot{0, server.ItemStack{ID: world.ItemIDs["crafting_table"], Count: 1}}
			oak := func(slot int16, count int32) recipeTableSlot {
				if count == 0 {
					return recipeTableSlot{slot: slot}
				}
				return recipeTableSlot{slot, server.ItemStack{ID: world.ItemIDs["oak_planks"], Count: count}}
			}
			wire.place("first", false, 601, 1, 16,
				result, oak(1, 1), oak(2, 1), oak(4, 1), oak(5, 1), oak(37, 16))
			wire.click("lift-hotbar", 37, 0, "-", stackKey(oak(37, 16).stack))
			wire.click("add-one", 1, 1, stackKey(oak(1, 2).stack), stackKey(oak(37, 15).stack))
			wire.click("restore-hotbar", 37, 0, stackKey(oak(37, 15).stack), "-")
			if d.snap.menu[1] != stackKey(oak(1, 2).stack) || d.snap.menu[2] != stackKey(oak(2, 1).stack) ||
				d.snap.menu[4] != stackKey(oak(4, 1).stack) || d.snap.menu[5] != stackKey(oak(5, 1).stack) ||
				wire.inventory(602) != recipeTableInventory(15) {
				t.Fatalf("uneven matching grid or stock missing: %v", d.snap.menu)
			}
			wire.place("uneven-normal", false, 603, 2, 12,
				result, oak(2, 2), oak(4, 2), oak(5, 2), oak(37, 12))
			wire.place("make-all", true, 604, 5, 0,
				result, oak(1, 5), oak(2, 5), oak(4, 5), oak(5, 5), oak(37, 0))
			wire.place("normal-at-maximum", false, 605, 5, 0, result)
		})
	}
}

type recipeTableSlot struct {
	slot  int16
	stack server.ItemStack
}

type recipeTableEvent struct {
	id, window, revision int32
	item                 recipeTableSlot
}

func (e recipeTableEvent) String() string {
	return fmt.Sprintf("%#x window=%d revision=%d slot=%d stack=%s", e.id, e.window, e.revision, e.item.slot, stackKey(e.item.stack))
}

type recipeTableWire struct {
	t            *testing.T
	ctx          context.Context
	actor        *conformance.PlayClient
	driver       *clickDriver
	display, ack int32
	events       []recipeTableEvent
}

func (w *recipeTableWire) observe(p conformance.Packet) {
	w.t.Helper()
	event := recipeTableEvent{id: p.ID}
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlayOpenScreen:
		window, a := r.VarInt()
		menu, b := r.VarInt()
		if a != nil || b != nil || window <= 0 || menu != 12 || w.driver.win >= 0 {
			w.t.Fatalf("unexpected menu open %x", p.Data)
		}
	case server.IDPlayBlockChangedAck:
		got, err := r.VarInt()
		if err != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid use ACK %x", p.Data)
		}
		w.ack = got
		return
	case server.IDPlayContainerContent, server.IDPlayContainerSlot:
		window, a := r.VarInt()
		revision, b := r.VarInt()
		if a != nil || b != nil {
			w.t.Fatalf("invalid menu header %#x %x", p.ID, p.Data)
		}
		event.window, event.revision = window, revision
		if p.ID == server.IDPlayContainerSlot {
			slot, a := r.Short()
			stack, b := readSlotBB(r)
			if a != nil || b != nil || r.Remaining() != 0 {
				w.t.Fatalf("invalid typed slot %x: %v/%v", p.Data, a, b)
			}
			event.item = recipeTableSlot{slot, stack}
		} else if size, err := r.VarInt(); err != nil || size != 46 {
			w.t.Fatalf("invalid table or player contents %x", p.Data)
		}
	case server.IDPlayContainerClose:
		w.t.Fatalf("unexpected menu close %x", p.Data)
	case server.IDPlaySetCarriedItem:
		stack, err := readSlotBB(r)
		if err != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid cursor %x: %v", p.Data, err)
		}
		event.item.stack = stack
	case server.IDPlaySetPlayerInventory:
		index, a := r.VarInt()
		stack, b := readSlotBB(r)
		if a != nil || b != nil || index < 0 || index > 32767 || r.Remaining() != 0 {
			w.t.Fatalf("invalid inventory packet %x: %v/%v", p.Data, a, b)
		}
		event.item = recipeTableSlot{int16(index), stack}
	case server.IDPlayContainerProperty, 0x3f: // Place Ghost Recipe.
	default:
		return
	}
	w.events = append(w.events, event)
	w.driver.foldPkts([]usePkt{{id: p.ID, data: p.Data}})
}

func (w *recipeTableWire) send(id int32, body []byte) {
	w.t.Helper()
	if err := w.actor.SendPacket(id, body); err != nil {
		w.t.Fatal(err)
	}
}

func (w *recipeTableWire) fence(label string) {
	w.t.Helper()
	noteUseFence(w.t, w.ctx, w.actor, "recipe-table-wire-"+label, w.observe)
}

func (w *recipeTableWire) inventory(tx int32) [36]noteUseStack {
	w.t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(w.actor.EntityID)
	w.send(server.IDPlayEntityTagQuerySB, query.Bytes())
	packet := waitNoteUsePacket(w.t, w.ctx, w.actor, "typed recipe-book stock", func(p conformance.Packet) bool {
		w.observe(p)
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	id, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	tag, ok := value.(map[string]any)
	if a != nil || b != nil || r.Len() != 0 || id != tx || !ok {
		w.t.Fatalf("invalid typed inventory reply for transaction %d: %x", tx, packet.Data)
	}
	w.events = append(w.events, recipeTableEvent{id: packet.ID})
	return readRecipeQuantityInventory(w.t, tag)
}

func (w *recipeTableWire) click(label string, slot int16, button byte, stack, cursor string) {
	w.t.Helper()
	d := w.driver
	state, prior := d.state, d.snap.carried
	wholePut := cursor == "-" && d.snap.menu[int32(slot)] == "-" && stack == prior
	var b protocol.Buffer
	b.VarInt(d.win)
	b.VarInt(state)
	b.Short(slot)
	b.Byte(button)
	b.VarInt(0)
	b.VarInt(0)
	b.Bool(false)
	w.send(server.IDPlayClickContainerSB, b.Bytes())
	waitNoteUsePacket(w.t, w.ctx, w.actor, label, func(p conformance.Packet) bool {
		w.observe(p)
		return d.state != state && d.snap.menu[int32(slot)] == stack &&
			(d.snap.carried == cursor || wholePut && d.snap.carried == prior)
	})
	w.fence(label)
	if wholePut && d.snap.carried == prior {
		// The whole prior cursor arrived in the previously empty slot.
		d.snap.carried = "-"
	}
	if d.snap.menu[int32(slot)] != stack || d.snap.carried != cursor {
		w.t.Fatalf("%s slot=%s cursor=%s, want %s/%s", label, d.snap.menu[int32(slot)], d.snap.carried, stack, cursor)
	}
}

func (w *recipeTableWire) place(label string, all bool, tx, perCell, remaining int32, want ...recipeTableSlot) {
	w.t.Helper()
	d := w.driver
	w.fence(label + "-before")
	window, state := d.win, d.state
	w.events = nil
	var place protocol.Buffer
	place.VarInt(window)
	place.VarInt(w.display)
	place.Bool(all)
	w.send(server.IDPlayPlaceRecipeSB, place.Bytes())
	waitNotePlaybackTicks(w.t, w.ctx, w.actor, 4, w.observe)
	inventory := w.inventory(tx)
	w.fence(label + "-after")
	w.t.Logf("%s state=%d->%d receipts=%v", label, state, d.state, w.events)
	if len(w.events) != len(want)+1 || w.events[len(w.events)-1].id != server.IDPlayTagQueryCB {
		w.t.Errorf("%s expected %d active slots and the owner query only, got %v", label, len(want), w.events)
	} else {
		for i, item := range want {
			expected := recipeTableEvent{id: server.IDPlayContainerSlot, window: window, revision: (state + int32(i+1)) & 32767, item: item}
			if got := w.events[i]; got != expected {
				w.t.Errorf("%s receipt %d got %v, want %v", label, i, got, expected)
			}
		}
	}
	if d.state != (state+int32(len(want)))&32767 {
		w.t.Errorf("%s final revision=%d, want %d", label, d.state, (state+int32(len(want)))&32767)
	}
	if inventory != recipeTableInventory(remaining) || d.snap.carried != "-" ||
		d.snap.menu[0] != recipeQuantityStack("minecraft:crafting_table", 1) || d.win != window {
		w.t.Fatalf("%s incorrect inventory, cursor, result or active table: %v %s %s %d", label, inventory, d.snap.carried, d.snap.menu[0], d.win)
	}
	checkRecipeQuantityInventory(w.t, d, inventory)
	oak := recipeQuantityStack("minecraft:oak_planks", perCell)
	for i, stack := range [9]string{oak, oak, "-", oak, oak, "-", "-", "-", "-"} {
		if got := d.snap.menu[int32(i+1)]; got != stack {
			w.t.Fatalf("%s grid slot %d=%s, want %s", label, i+1, got, stack)
		}
	}
}

func recipeTableInventory(oak int32) [36]noteUseStack {
	if oak == 0 {
		return [36]noteUseStack{}
	}
	return [36]noteUseStack{{Item: "minecraft:oak_planks", Count: oak}}
}
