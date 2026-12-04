//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const activeBookPlayer, activeBookClock = "ActiveBookRead", "ActiveBookTime"

// TestWrittenBookActiveChestParity checks active-menu slot synchronization
// before the first opening of a held book and the repeat-open control.
func TestWrittenBookActiveChestParity(t *testing.T) {
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(activeBookPlayer)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(activeBookPlayer, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, activeBookPlayer)
			d := movingBorderDriver{t: t, ctx: ctx, client: client}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, client, [3]float64{7.5, 162, 9.5})
			movingBorderReply(t, d.command("setblock 7 162 8 minecraft:chest[facing=north,type=single]"), "commands.setblock.success")
			movingBorderReply(t, d.command("item replace block 7 162 8 container.0 with minecraft:stick 3"), "commands.item.block.set.success")
			movingBorderReply(t, d.command("scoreboard objectives add "+activeBookClock+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+activeBookClock), "commands.scoreboard.objectives.display.set")

			seed := dynamicBookSeed{
				inventorySlot: "weapon.mainhand", menuSlot: 36, title: "Chest menu book", generation: 1,
				pages: `[{raw:"Literal page",filtered:"Filtered page"}]`,
			}
			held := seedWrittenHotbarBook(t, ctx, client, seed)
			original := held.stacks[seed.menuSlot]
			before := queryWrittenHotbarBook(t, ctx, client, 200, seed, held.read)
			wantPage := map[string]any{"raw": "Literal page", "filtered": "Filtered page"}
			wantPages := nbt.List{Elem: nbt.TagCompound, Items: []any{wantPage}}
			if flag := before["resolved"]; flag != nil && flag != int8(0) || !reflect.DeepEqual(before["pages"], wantPages) {
				t.Fatalf("invalid initially unresolved held book %#v", before)
			}

			wire := &activeMenuBookWire{t: t, states: map[int32]int32{0: held.state}, frame: -1}
			wire.openChest(ctx, client, 710, original)
			if wire.frame < 0 {
				waitNoteUsePacket(t, ctx, client, "initial play_time receipt", func(p conformance.Packet) bool {
					wire.read(p)
					return wire.frame >= 0
				})
			}
			menuBook := queryWrittenHotbarBook(t, ctx, client, 201, seed, wire.read)
			noteUseFence(t, ctx, client, "active-book-ready", wire.read)
			if wire.window != 1 || !reflect.DeepEqual(before, menuBook) {
				t.Fatalf("chest setup changed window or held book: window=%d book=%#v", wire.window, menuBook)
			}
			t.Logf("setup window 0 and window 1 slot 54 hold the same unresolved book, events=%v", wire.events)

			wantBook := maps.Clone(menuBook)
			wantBook["resolved"] = int8(1)
			for useIndex, sequence := range []int32{711, 713} {
				state := maps.Clone(wire.states)

				wire.events = nil
				var use protocol.Buffer
				use.VarInt(0)
				use.VarInt(sequence)
				use.Float(180)
				use.Float(0)
				if err := client.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
					t.Fatal(err)
				}
				after := queryWrittenHotbarBook(t, ctx, client, int32(202+useIndex), seed, wire.read)
				playerStart := wire.frame
				start, end := waitNotePlaybackTicks(t, ctx, client, 4, wire.read)
				if wire.frame < playerStart+2 {
					waitNoteUsePacket(t, ctx, client, "two player passes after owner query", func(p conformance.Packet) bool {
						wire.read(p)
						return wire.frame >= playerStart+2
					})
				}
				noteUseFence(t, ctx, client, fmt.Sprintf("active-book-use-%d", sequence), wire.read)
				wire.checkUse(sequence, state, useIndex == 0, seed, wantPage)
				if !reflect.DeepEqual(after, wantBook) {
					t.Fatalf("air use %d owner book=%#v, want %#v", sequence, after, wantBook)
				}
				t.Logf("air use %d window states=%v to %v player passes=%d to %d world age=%d to %d events=%v",
					sequence, state, wire.states, playerStart, wire.frame, start, end, wire.events)
			}
		})
	}
}

type activeBookEvent struct {
	id, window, state, value int32
	slot                     int16
	payload                  []byte
	detail                   string
}

func (event activeBookEvent) String() string { return event.detail }

type activeMenuBookWire struct {
	t                          *testing.T
	window, menu, ack, frame   int32
	states                     map[int32]int32
	fullWindow, fullSlots      int32
	fullBook, containerWitness server.ItemStack
	events                     []activeBookEvent
}

func (w *activeMenuBookWire) openChest(ctx context.Context, client *conformance.PlayClient, seq int32, wantBook server.ItemStack) {
	w.t.Helper()
	w.fullWindow = 0
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(7, 162, 8)
	use.VarInt(1)
	use.Float(0.5)
	use.Float(1)
	use.Float(0.5)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(seq)
	if err := client.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
		w.t.Fatal(err)
	}
	waitNoteUsePacket(w.t, ctx, client, fmt.Sprintf("chest use ACK %d and full window", seq), func(p conformance.Packet) bool {
		w.read(p)
		return w.ack == seq && w.window != 0 && w.fullWindow == w.window
	})
	if w.window != 1 || w.menu != 2 || w.fullSlots != 63 ||
		w.containerWitness.ID != world.ItemIDs["stick"] || w.containerWitness.Count != 3 ||
		w.fullBook != wantBook {
		w.t.Fatalf("invalid chest view window=%d menu=%d size=%d chest slot0=%+v hotbar slot54=%+v want %+v",
			w.window, w.menu, w.fullSlots, w.containerWitness, w.fullBook, wantBook)
	}
}

func (w *activeMenuBookWire) checkUse(seq int32, before map[int32]int32, first bool, seed dynamicBookSeed, page map[string]any) {
	w.t.Helper()
	var effects []activeBookEvent
	var acks []int32
	for _, event := range w.events {
		switch event.id {
		case server.IDPlayBlockChangedAck:
			acks = append(acks, event.value)
		case server.IDPlayTagQueryCB:
			// The transaction and body are checked by the owner query.
		default:
			effects = append(effects, event)
		}
	}
	if len(acks) != 1 || acks[0] != seq {
		w.t.Fatalf("air use %d acknowledgments=%v, want one matching sequence", seq, acks)
	}
	wantState := maps.Clone(before)
	openAt := 0
	if first {
		openAt = 1
		wantState[1] = (wantState[1] + 1) & 32767
	}
	if w.window != 1 || !maps.Equal(w.states, wantState) {
		w.t.Fatalf("air use %d active window=%d states=%v to %v, want window 1 states=%v. Packets: %v",
			seq, w.window, before, w.states, wantState, w.events)
	}
	if len(effects) != openAt+1 || effects[openAt].id != server.IDPlayOpenBook || effects[openAt].value != 0 {
		w.t.Fatalf("air use %d effects=%v, want one main-hand Open Book at position %d", seq, effects, openAt)
	}
	if first {
		slot := effects[0]
		if slot.id != server.IDPlayContainerSlot || slot.window != 1 || slot.state != wantState[1] || slot.slot != 54 {
			w.t.Fatalf("air use %d first effect=%v, want window 1 state %d slot 54", seq, slot, wantState[1])
		}
		checkDynamicBookSlot(w.t, slot.payload, seed, []map[string]any{page})
	}
}

func (w *activeMenuBookWire) read(p conformance.Packet) {
	w.t.Helper()
	r := protocol.NewPacketReader(p.Data)
	event := activeBookEvent{id: p.ID}
	switch p.ID {
	case server.IDPlayUpdateScore:
		holder, a := r.String()
		objective, b := r.String()
		value, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			w.t.Fatalf("invalid play_time receipt %x", p.Data)
		}
		if holder == activeBookPlayer && objective == activeBookClock {
			w.frame = value
		}
	case server.IDPlayBlockChangedAck, server.IDPlayContainerClose, server.IDPlayOpenBook, server.IDPlayTagQueryCB:
		value, err := r.VarInt()
		if err != nil || p.ID != server.IDPlayTagQueryCB && r.Remaining() != 0 {
			w.t.Fatalf("invalid receipt id=%#x data=%x", p.ID, p.Data)
		}
		event.value = value
		switch p.ID {
		case server.IDPlayBlockChangedAck:
			w.ack = value
			event.detail = fmt.Sprintf("ack(%d)", value)
		case server.IDPlayContainerClose:
			if w.window == value {
				w.window = 0
			}
			event.detail = fmt.Sprintf("close(%d)", value)
		case server.IDPlayOpenBook:
			if value < 0 || value > 1 {
				w.t.Fatalf("invalid Open Book hand %d", value)
			}
			event.detail = fmt.Sprintf("open book(hand=%d)", value)
		case server.IDPlayTagQueryCB:
			event.detail = fmt.Sprintf("owner tag query(%d)", value)
		}
	case server.IDPlayOpenScreen:
		window, a := r.VarInt()
		menu, b := r.VarInt()
		title, c := nbt.ReadUnnamed(pktReader{r})
		if a != nil || b != nil || c != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid screen packet %x", p.Data)
		}
		w.window, w.menu = window, menu
		event.detail = fmt.Sprintf("screen(window=%d menu=%d title=%#v)", window, menu, title)
	case server.IDPlayContainerContent:
		window, a := r.VarInt()
		state, b := r.VarInt()
		count, c := r.VarInt()
		if a != nil || b != nil || c != nil || count < 0 || count > 128 {
			w.t.Fatalf("invalid container content header %x", p.Data)
		}
		w.states[window] = state
		var first, book server.ItemStack
		hotbar := int32(54)
		if window == 0 {
			hotbar = 36
		}
		for i := range count {
			item := w.readSlot(r, p)
			switch i {
			case 0:
				first = item
			case hotbar:
				book = item
			}
		}
		carried := w.readSlot(r, p)
		if r.Remaining() != 0 {
			w.t.Fatalf("unexpected trailing bytes in window %d contents: %x", window, p.Data)
		}
		if window != 0 {
			w.fullWindow, w.fullSlots, w.fullBook, w.containerWitness = window, count, book, first
		}
		event.detail = fmt.Sprintf("contents(window=%d state=%d slots=%d hotbar.%d=%s carried=%d/%d)",
			window, state, count, hotbar, book.BookWritten, carried.ID, carried.Count)
	case server.IDPlayContainerSlot:
		window, a := r.VarInt()
		state, b := r.VarInt()
		slot, c := r.Short()
		if a != nil || b != nil || c != nil {
			w.t.Fatalf("invalid container slot header %x", p.Data)
		}
		w.states[window] = state
		event.window, event.slot, event.state = window, slot, state
		if window == 0 && slot == 36 || window != 0 && slot == 54 {
			start := len(p.Data) - r.Remaining()
			item := w.readSlot(r, p)
			event.payload = bytes.Clone(p.Data[start:])
			event.detail = fmt.Sprintf("slot(window=%d state=%d slot=%d item=%d/%d book=%s)", window, state, slot, item.ID, item.Count, item.BookWritten)
		} else {
			event.detail = fmt.Sprintf("slot(window=%d state=%d slot=%d raw=%x)", window, state, slot, p.Data)
		}
	case server.IDPlaySetPlayerInventory:
		slot, err := r.VarInt()
		if err != nil {
			w.t.Fatalf("invalid player inventory slot %x", p.Data)
		}
		item := w.readSlot(r, p)
		event.detail = fmt.Sprintf("player inventory(slot=%d item=%d/%d book=%s)", slot, item.ID, item.Count, item.BookWritten)
	case server.IDPlaySetCarriedItem:
		item := w.readSlot(r, p)
		event.detail = fmt.Sprintf("carried(item=%d/%d book=%s)", item.ID, item.Count, item.BookWritten)
	}
	if event.detail != "" {
		w.events = append(w.events, event)
	}
}

func (w *activeMenuBookWire) readSlot(r *protocol.PacketReader, p conformance.Packet) server.ItemStack {
	w.t.Helper()
	item, err := readSlotBB(r)
	if err != nil || p.ID != server.IDPlayContainerContent && r.Remaining() != 0 {
		w.t.Fatalf("invalid slot id=%#x data=%x remaining=%d error=%v", p.ID, p.Data, r.Remaining(), err)
	}
	return item
}
