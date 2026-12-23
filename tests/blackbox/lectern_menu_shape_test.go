//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestLecternMenuShapeParity checks the one-slot menu, shift-click
// behavior, and the page and take buttons for a literal book.
func TestLecternMenuShapeParity(t *testing.T) {
	const player = "LecternShape"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(player)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(player, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, player)
			d := movingBorderDriver{t: t, ctx: ctx, client: client}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, client, [3]float64{7.5, 162, 9.5})
			movingBorderReply(t, d.command("setblock 7 162 8 minecraft:lectern[facing=north,has_book=false,powered=false]"), "commands.setblock.success")
			movingBorderReply(t, d.command("item replace entity @s hotbar.1 with minecraft:stick 3"), "commands.item.entity.set.success.single")
			noteUseCondition(t, &d, "if block 7 162 8 minecraft:lectern[has_book=false,powered=false]")

			pos := [3]int32{7, 162, 8}
			seed := dynamicBookSeed{
				inventorySlot: "weapon.mainhand", menuSlot: 36, title: "Menu shape", generation: 1,
				pages: `[{raw:"First page",filtered:"Filtered first"},{raw:"Second page",filtered:"Filtered second"}]`,
			}
			pages := []map[string]any{
				{"raw": "First page", "filtered": "Filtered first"},
				{"raw": "Second page", "filtered": "Filtered second"},
			}
			held := seedWrittenHotbarBook(t, ctx, client, seed)
			bookBefore := queryWrittenHotbarBook(t, ctx, client, 200, seed, held.read)
			if flag := bookBefore["resolved"]; flag != nil && flag != int8(0) ||
				!reflect.DeepEqual(bookBefore["pages"], nbt.List{Elem: nbt.TagCompound, Items: []any{pages[0], pages[1]}}) {
				t.Fatalf("invalid literal input %#v", bookBefore)
			}

			wire := &lecternShapeWire{t: t}
			wire.use(ctx, client, pos, 220)
			placed := wire.query(ctx, client, &pos, 201)
			if wire.placed == nil {
				waitNoteUsePacket(t, ctx, client, "lectern placement inventory update", func(p conformance.Packet) bool {
					wire.read(p)
					return wire.placed != nil
				})
			}
			var consumed protocol.Buffer
			consumed.VarInt(0)
			consumed.VarInt(4) // join, sentinel, book, consumption
			consumed.Short(seed.menuSlot)
			consumed.VarInt(0)
			if !bytes.Equal(wire.placed, consumed.Bytes()) {
				t.Fatalf("placement inventory update %x, want %x", wire.placed, consumed.Bytes())
			}
			placedStack, _ := placed["Book"].(map[string]any)
			components, _ := placedStack["components"].(map[string]any)
			placedBook, _ := components["minecraft:written_book_content"].(map[string]any)
			if placedStack["id"] != "minecraft:written_book" || placed["Page"] != int32(0) ||
				placedBook["resolved"] != int8(1) || !reflect.DeepEqual(placedBook["pages"], bookBefore["pages"]) {
				t.Fatalf("placement did not preserve the two literal book pages: %#v", placed)
			}
			noteUseCondition(t, &d, "if block 7 162 8 minecraft:lectern[has_book=true,powered=false]")

			wire.events = nil
			wire.use(ctx, client, pos, 221)
			waitNotePlaybackTicks(t, ctx, client, 4, wire.read)
			noteUseFence(t, ctx, client, "lectern-shape-open", wire.read)
			window := wire.window
			if window <= 0 || wire.menu != 17 || !reflect.DeepEqual(wire.title, map[string]any{"translate": "container.lectern"}) ||
				wire.firstContent == nil || wire.firstContent.window != window || wire.pageWindow != window || wire.page != 0 {
				t.Fatalf("lectern screen, content or initial page property missing: %v", wire.events)
			}
			content := wire.firstContent
			if content.count != 1 || content.state != 1 || !content.carried.Empty() {
				t.Errorf("opening content window=%d state=%d slots=%d carried=%+v, want state 1, one book slot and an empty cursor",
					content.window, content.state, content.count, content.carried)
			}
			checkDynamicBookSlot(t, content.book, seed, pages)
			t.Logf("opening packets: %v", wire.events)

			ownerBefore := wire.query(ctx, client, nil, 202)
			snapshot, ok := ownerBefore["Inventory"].(nbt.List)
			if ownerBefore["SelectedItemSlot"] != int32(0) || !ok || len(snapshot.Items) != 1 {
				t.Fatalf("placement left unexpected player inventory: %#v", ownerBefore["Inventory"])
			}
			sentinel, ok := snapshot.Items[0].(map[string]any)
			if !ok || sentinel["Slot"] != int8(1) || sentinel["id"] != "minecraft:stick" || sentinel["count"] != int32(3) {
				t.Fatalf("player hotbar sentinel missing: %#v", snapshot)
			}
			blockBefore := wire.query(ctx, client, &pos, 203)

			// A normal quick move of the real book slot. The client
			// predicts no changed slots and an empty cursor.
			wire.events = nil
			var click protocol.Buffer
			click.VarInt(window)
			click.VarInt(wire.state)
			click.Short(0)
			click.Byte(0)
			click.VarInt(1)
			click.VarInt(0)
			click.Bool(false)
			if err := client.SendPacket(server.IDPlayClickContainerSB, click.Bytes()); err != nil {
				t.Fatal(err)
			}
			waitNotePlaybackTicks(t, ctx, client, 4, wire.read)
			ownerAfter := wire.query(ctx, client, nil, 204)
			blockAfter := wire.query(ctx, client, &pos, 205)
			noteUseFence(t, ctx, client, "lectern-shape-shift", wire.read)
			if wire.window != window || ownerAfter["SelectedItemSlot"] != int32(0) || !reflect.DeepEqual(ownerAfter["Inventory"], snapshot) ||
				!reflect.DeepEqual(blockAfter, blockBefore) {
				t.Fatalf("slot-0 quick move changed the lectern or player: window=%d inventory=%#v block=%#v packets=%v",
					wire.window, ownerAfter["Inventory"], blockAfter, wire.events)
			}
			t.Logf("quick move packets: %v", wire.events)

			// Use the same open menu and buttons before and after changing mode.
			// Each tag reply follows its button on the server's packet owner.
			movingBorderReply(t, d.command("gamemode spectator @s"), "commands.gamemode.success.self")
			for i, button := range []int32{101, 3} {
				wire.events = nil
				wire.button(client, window, button)
				block := wire.query(ctx, client, &pos, 210+int32(i))
				owner := wire.query(ctx, client, nil, 220+int32(i))
				if wire.window != window || wire.page != 0 || !reflect.DeepEqual(block, blockBefore) ||
					!reflect.DeepEqual(owner["Inventory"], snapshot) || len(wire.events) != 2 {
					t.Fatalf("spectator button %d: window=%d page=%d block=%#v inventory=%#v packets=%v",
						button, wire.window, wire.page, block, owner["Inventory"], wire.events)
				}
			}
			movingBorderReply(t, d.command("gamemode survival @s"), "commands.gamemode.success.self")

			wire.events = nil
			wire.button(client, window, 101)
			waitNoteUsePacket(t, ctx, client, "lectern page 1 property", func(p conformance.Packet) bool {
				wire.read(p)
				return wire.pageWindow == window && wire.page == 1
			})
			turned := wire.query(ctx, client, &pos, 206)
			if turned["Page"] != int32(1) || !reflect.DeepEqual(turned["Book"], placedStack) {
				t.Fatalf("page button changed the wrong lectern data: %#v", turned)
			}
			t.Logf("page button packets: %v", wire.events)

			wire.events = nil
			wire.take = make([]conformance.Packet, 0, 4)
			wire.button(client, window, 3)
			waitNoteUsePacket(t, ctx, client, "lectern close and hotbar return", func(p conformance.Packet) bool {
				wire.read(p)
				return wire.closed == window && len(wire.take) >= 4
			})
			returned := queryWrittenHotbarBook(t, ctx, client, 207, seed, wire.read)
			empty := wire.query(ctx, client, &pos, 208)
			noteUseFence(t, ctx, client, "lectern-shape-take", wire.read)
			if !reflect.DeepEqual(returned, placedBook) || empty["Book"] != nil {
				t.Fatalf("take did not return the same book and empty the lectern: returned=%#v lectern=%#v", returned, empty)
			}
			noteUseCondition(t, &d, "if block 7 162 8 minecraft:lectern[has_book=false,powered=false]")
			t.Logf("take button packets: %v", wire.events)
			wire.checkTake(window, seed, pages)
		})
	}
}

type lecternShapeContent struct {
	window, state, count int32
	book                 []byte
	carried              server.ItemStack
}

type lecternShapeWire struct {
	t                        *testing.T
	window, menu, state, ack int32
	title                    any
	pageWindow, closed       int32
	page                     int16
	firstContent             *lecternShapeContent
	events                   []string
	placed                   []byte
	take                     []conformance.Packet
}

// The book returns to the inventory only after the lectern closes. The tag
// replies can interleave with the inventory update, so compare menu traffic.
func (w *lecternShapeWire) checkTake(window int32, seed dynamicBookSeed, pages []map[string]any) {
	w.t.Helper()
	want := []int32{server.IDPlayContainerSlot, server.IDPlayContainerProperty, server.IDPlayContainerClose, server.IDPlayContainerSlot}
	if len(w.take) != len(want) {
		w.t.Fatalf("unexpected take packets: %v", w.events)
	}
	for i, id := range want {
		if w.take[i].ID != id {
			w.t.Fatalf("take packet %d: want %#x, got %v", i, id, w.events)
		}
	}
	var empty, reset, closeMenu, hotbar protocol.Buffer
	empty.VarInt(window)
	empty.VarInt(2)
	empty.Short(0)
	empty.VarInt(0)
	reset.VarInt(window)
	reset.Short(0)
	reset.Short(0)
	closeMenu.VarInt(window)
	hotbar.VarInt(0)
	hotbar.VarInt(5)
	hotbar.Short(seed.menuSlot)
	if !bytes.Equal(w.take[0].Data, empty.Bytes()) || !bytes.Equal(w.take[1].Data, reset.Bytes()) ||
		!bytes.Equal(w.take[2].Data, closeMenu.Bytes()) || !bytes.HasPrefix(w.take[3].Data, hotbar.Bytes()) {
		w.t.Fatalf("unexpected take bodies: %v", w.events)
	}
	checkDynamicBookSlot(w.t, w.take[3].Data[len(hotbar.Bytes()):], seed, pages)
}

func (w *lecternShapeWire) use(ctx context.Context, client *conformance.PlayClient, pos [3]int32, seq int32) {
	w.t.Helper()
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(pos[0], pos[1], pos[2])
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
	waitNoteUsePacket(w.t, ctx, client, fmt.Sprintf("lectern use ACK %d", seq), func(p conformance.Packet) bool {
		w.read(p)
		return w.ack == seq
	})
}

func (w *lecternShapeWire) button(client *conformance.PlayClient, window, button int32) {
	w.t.Helper()
	var b protocol.Buffer
	b.VarInt(window)
	b.VarInt(button)
	if err := client.SendPacket(server.IDPlayContainerButtonClickSB, b.Bytes()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *lecternShapeWire) query(ctx context.Context, client *conformance.PlayClient, pos *[3]int32, tx int32) map[string]any {
	w.t.Helper()
	var b protocol.Buffer
	b.VarInt(tx)
	id := int32(server.IDPlayEntityTagQuerySB)
	if pos == nil {
		b.VarInt(client.EntityID)
	} else {
		id = server.IDPlayBlockEntityTagQuerySB
		b.Position(pos[0], pos[1], pos[2])
	}
	if err := client.SendPacket(id, b.Bytes()); err != nil {
		w.t.Fatal(err)
	}
	p := waitNoteUsePacket(w.t, ctx, client, fmt.Sprintf("lectern tag query %d", tx), func(p conformance.Packet) bool {
		w.read(p)
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(p.Data)
	got, a := protocol.ReadVarInt(r)
	value, bErr := nbt.ReadUnnamed(r)
	tag, ok := value.(map[string]any)
	if a != nil || bErr != nil || got != tx || !ok || r.Len() != 0 {
		w.t.Fatalf("invalid lectern query %d: got=%d type=%T remaining=%d errors=%v/%v", tx, got, value, r.Len(), a, bErr)
	}
	return tag
}

func (w *lecternShapeWire) read(p conformance.Packet) {
	w.t.Helper()
	r := protocol.NewPacketReader(p.Data)
	var event string
	switch p.ID {
	case server.IDPlayBlockChangedAck, server.IDPlayContainerClose, server.IDPlayTagQueryCB:
		value, err := r.VarInt()
		if err != nil || p.ID != server.IDPlayTagQueryCB && r.Remaining() != 0 {
			w.t.Fatalf("invalid receipt id=%#x data=%x", p.ID, p.Data)
		}
		switch p.ID {
		case server.IDPlayBlockChangedAck:
			w.ack = value
			event = fmt.Sprintf("ack(%d)", value)
		case server.IDPlayContainerClose:
			w.closed = value
			if w.window == value {
				w.window = 0
			}
			event = fmt.Sprintf("close(window=%d)", value)
		case server.IDPlayTagQueryCB:
			event = fmt.Sprintf("tag(%d)", value)
		}
	case server.IDPlayOpenScreen:
		window, a := r.VarInt()
		menu, b := r.VarInt()
		title, c := nbt.ReadUnnamed(pktReader{r})
		if a != nil || b != nil || c != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid lectern screen %x", p.Data)
		}
		w.window, w.menu, w.title = window, menu, title
		event = fmt.Sprintf("screen(window=%d menu=%d title=%#v)", window, menu, title)
	case server.IDPlayContainerContent:
		window, a := r.VarInt()
		state, b := r.VarInt()
		count, c := r.VarInt()
		if a != nil || b != nil || c != nil || count < 0 || count > 128 {
			w.t.Fatalf("invalid contents header %x", p.Data)
		}
		content := lecternShapeContent{window: window, state: state, count: count}
		for i := range count {
			start := len(p.Data) - r.Remaining()
			_, err := readSlotBB(r)
			if err != nil {
				w.t.Fatalf("invalid window %d slot %d in %x: %v", window, i, p.Data, err)
			}
			if i == 0 {
				content.book = bytes.Clone(p.Data[start : len(p.Data)-r.Remaining()])
			}
		}
		carried, err := readSlotBB(r)
		if err != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid cursor in contents %x: %v", p.Data, err)
		}
		content.carried = carried
		if window != 0 {
			w.state = state
			if w.firstContent == nil {
				w.firstContent = &content
			}
		}
		event = fmt.Sprintf("contents(window=%d state=%d slots=%d carried=%d/%d)", window, state, count, carried.ID, carried.Count)
	case server.IDPlayContainerSlot:
		window, a := r.VarInt()
		state, b := r.VarInt()
		slot, c := r.Short()
		if a != nil || b != nil || c != nil {
			w.t.Fatalf("invalid slot header %x", p.Data)
		}
		if window == 0 && w.placed == nil {
			w.placed = bytes.Clone(p.Data)
		}
		if window == w.window && window != 0 {
			w.state = state
		}
		event = fmt.Sprintf("slot(window=%d state=%d slot=%d)", window, state, slot)
	case server.IDPlayContainerProperty:
		window, a := r.VarInt()
		property, b := r.Short()
		page, c := r.Short()
		if a != nil || b != nil || c != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid lectern property %x", p.Data)
		}
		if property == 0 {
			w.pageWindow, w.page = window, page
		}
		event = fmt.Sprintf("property(window=%d id=%d value=%d)", window, property, page)
	case server.IDPlaySetPlayerInventory, server.IDPlaySetCarriedItem:
		event = fmt.Sprintf("inventory(id=%#x data=%x)", p.ID, p.Data)
	}
	if event != "" {
		if w.take != nil && p.ID != server.IDPlayTagQueryCB && p.ID != server.IDPlayBlockChangedAck {
			w.take = append(w.take, p)
		}
		w.events = append(w.events, event)
	}
}
