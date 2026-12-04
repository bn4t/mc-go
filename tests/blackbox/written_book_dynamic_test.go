//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const (
	dynamicBookReader   = "DynamicBookRead"
	dynamicBookSelected = int16(3)
)

type dynamicBookSeed struct {
	inventorySlot string
	menuSlot      int16
	title         string
	generation    int32
	pages         string
}

var dynamicBookSeeds = [3]dynamicBookSeed{
	{"hotbar.0", 36, "Unselected Sentinel", 1, `[{raw:"Never opened",filtered:"Unselected"}]`},
	{"hotbar.3", 39, "Selected Dynamic", 1, `[{raw:{selector:"@s",color:"aqua",extra:[{text:" / ",bold:true},{score:{name:"#fixed",objective:"book_value"}}]},filtered:{score:{name:"*",objective:"book_value"},italic:true,extra:[{text:" / filtered"}]}}]`},
	{"weapon.offhand", 45, "Offhand Dynamic", 2, `[{raw:{score:{name:"#fixed",objective:"book_value"},bold:true,extra:[{text:" / offhand"}]},filtered:{selector:"@s",underlined:true,extra:[{text:" / alternate"}]}}]`},
}

// TestWrittenBookDynamicParity pins one-time page resolution and the slot
// update before Open Book for the selected hotbar and offhand stacks.
func TestWrittenBookDynamicParity(t *testing.T) {
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(dynamicBookReader)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(dynamicBookReader, 4)
		})
	defer targets.cleanup()
	for _, endpoint := range []struct{ name, address string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.address, 776, dynamicBookReader)
			d := movingBorderDriver{t: t, ctx: ctx, client: client}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			movingBorderReply(t, d.command("scoreboard objectives add book_value dummy"), "commands.scoreboard.objectives.add.success")
			setScores := func(owner, fixed int) {
				for _, score := range []struct {
					holder string
					value  int
				}{{"@s", owner}, {"#fixed", fixed}} {
					command := fmt.Sprintf("scoreboard players set %s book_value %d", score.holder, score.value)
					movingBorderReply(t, d.command(command), "commands.scoreboard.players.set.success.single")
				}
			}
			setScores(17, -7)
			var selected protocol.Buffer
			selected.Short(dynamicBookSelected)
			if err := client.SendPacket(server.IDPlayHeldChangeSB, selected.Bytes()); err != nil {
				t.Fatal(err)
			}

			wire := dynamicBookWire{t: t, stacks: make(map[int16]server.ItemStack)}
			for _, seed := range dynamicBookSeeds {
				cmd := fmt.Sprintf(`item replace entity @s %s with minecraft:written_book[minecraft:written_book_content={title:{raw:%q,filtered:%q},author:"Fixture",generation:%d,pages:%s}]`,
					seed.inventorySlot, seed.title, seed.title+" filtered", seed.generation, seed.pages)
				if err := client.Command(cmd); err != nil {
					t.Fatal(err)
				}
				var replies []conformance.Packet
				fence, done := context.WithTimeout(ctx, 15*time.Second)
				err := compactSaveFence(fence, client, fmt.Sprintf("book-ready-%d", seed.menuSlot), func(p conformance.Packet) {
					wire.read(p)
					if p.ID == server.IDPlaySystemChatCB {
						replies = append(replies, p)
					}
				})
				done()
				if err != nil {
					t.Fatalf("set up %s: %v", seed.inventorySlot, err)
				}
				movingBorderReply(t, replies, "commands.item.entity.set.success.single")
				hasBook := func() bool {
					return strings.HasPrefix(wire.stacks[seed.menuSlot].BookWritten, fmt.Sprintf("%q/", seed.title))
				}
				if !hasBook() {
					ready, stop := context.WithTimeout(ctx, 15*time.Second)
					_, err = client.WaitPacket(ready, func(p conformance.Packet) bool {
						wire.read(p)
						return hasBook()
					})
					stop()
					if err != nil {
						t.Fatalf("await %s inventory packet: %v", seed.inventorySlot, err)
					}
				}
				stack := wire.stacks[seed.menuSlot]
				if stack.ID != world.ItemIDs["written_book"] || stack.Count != 1 ||
					!strings.HasPrefix(stack.BookWritten, fmt.Sprintf("%q/", seed.title)) || !strings.HasSuffix(stack.BookWritten, "|false") {
					t.Fatalf("initial %s inventory slot id=%d count=%d book=%s", seed.inventorySlot, stack.ID, stack.Count, stack.BookWritten)
				}
			}
			before := queryDynamicBookPlayer(t, ctx, client, 1, wire.read)
			if !wire.stateSeen {
				t.Fatal("no window 0 state before the first use")
			}
			for i, book := range before {
				if flag := book["resolved"]; flag != nil && flag != int8(0) {
					t.Fatalf("initial %s already resolved: %#v", dynamicBookSeeds[i].inventorySlot, book)
				}
			}
			checkDynamicBookSeedPages(t, before)
			wantPages := resolvedDynamicBookPages()

			for step, use := range []struct {
				label string
				hand  int32
				book  int
				first bool
			}{
				{"selected first", 0, 1, true}, {"selected repeat", 0, 1, false},
				{"offhand first", 1, 2, true}, {"offhand repeat", 1, 2, false},
			} {
				// The selected book keeps its first result. The fresh
				// offhand book sees the new score of the fixed holder.
				if step == 1 {
					setScores(27, -19)
				}
				lastState := wire.state
				wire.events = nil
				var usePacket protocol.Buffer
				usePacket.VarInt(use.hand)
				usePacket.VarInt(int32(step + 1))
				usePacket.Float(0)
				usePacket.Float(0)
				if err := client.SendPacket(server.IDPlayUseItemSB, usePacket.Bytes()); err != nil {
					t.Fatal(err)
				}
				after := queryDynamicBookPlayer(t, ctx, client, int32(step+2), wire.read)
				wire.events = append(wire.events, dynamicBookEvent{id: server.IDPlayTagQueryCB})
				fence, done := context.WithTimeout(ctx, 15*time.Second)
				err := compactSaveFence(fence, client, fmt.Sprintf("book-used-%d", step), wire.read)
				done()
				if err != nil {
					t.Fatalf("%s following command fence: %v", use.label, err)
				}
				wire.checkOpen(use.label, use.hand, dynamicBookSeeds[use.book], lastState, use.first, wantPages[use.book])
				book := after[use.book]
				pages := nbt.List{Elem: nbt.TagCompound, Items: []any{wantPages[use.book]}}
				if book["resolved"] != int8(1) || !reflect.DeepEqual(book["pages"], pages) {
					t.Fatalf("%s live book: resolved=%#v pages=%#v, want resolved pages=%#v", use.label, book["resolved"], book["pages"], pages)
				}
				for i := range before {
					if (i != use.book || !use.first) && !reflect.DeepEqual(before[i], after[i]) {
						t.Fatalf("%s changed %s: before=%#v after=%#v", use.label, dynamicBookSeeds[i].inventorySlot, before[i], after[i])
					}
				}
				d.expectAge(age)
				t.Logf("%s window state %d to %d, resolved page read from owner's live NBT", use.label, lastState, wire.state)
				before = after
			}
		})
	}
}

func resolvedDynamicBookPages() [3]map[string]any {
	uuid := offlineUUIDBlackbox(dynamicBookReader)
	ownUUID := make([]int32, 4)
	for i := range ownUUID {
		ownUUID[i] = int32(binary.BigEndian.Uint32(uuid[4*i:]))
	}
	displayName := func(style string, value any, extra nbt.List) map[string]any {
		return map[string]any{
			"text": dynamicBookReader, "insertion": dynamicBookReader,
			"click_event": map[string]any{"action": "suggest_command", "command": "/tell " + dynamicBookReader + " "},
			"hover_event": map[string]any{
				"action": "show_entity", "id": "minecraft:player", "name": dynamicBookReader, "uuid": ownUUID,
			},
			style: value, "extra": extra,
		}
	}
	sibling := func(text string) nbt.List {
		return nbt.List{Elem: nbt.TagString, Items: []any{text}}
	}
	return [3]map[string]any{
		1: {
			"raw": displayName("color", "aqua", nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"text": " / ", "bold": int8(1)},
				map[string]any{"": "-7"},
			}}),
			"filtered": map[string]any{"text": "17", "italic": int8(1), "extra": sibling(" / filtered")},
		},
		2: {
			"raw":      map[string]any{"text": "-19", "bold": int8(1), "extra": sibling(" / offhand")},
			"filtered": displayName("underlined", int8(1), sibling(" / alternate")),
		},
	}
}

type dynamicBookEvent struct {
	id      int32
	state   int32
	slot    int16
	hand    int32
	payload []byte
}

type dynamicBookWire struct {
	t         *testing.T
	state     int32
	stateSeen bool
	stacks    map[int16]server.ItemStack
	events    []dynamicBookEvent
}

func (w *dynamicBookWire) read(p conformance.Packet) {
	w.t.Helper()
	r := protocol.NewPacketReader(p.Data)
	event := dynamicBookEvent{id: p.ID}
	switch p.ID {
	case server.IDPlayOpenBook:
		hand, err := r.VarInt()
		if err != nil || hand < 0 || hand > 1 || r.Remaining() != 0 {
			w.t.Fatalf("invalid Open Book payload %x: hand=%d err=%v", p.Data, hand, err)
		}
		event.hand = hand
	case server.IDPlayContainerContent, server.IDPlayContainerSlot:
		window, a := r.VarInt()
		state, b := r.VarInt()
		if a != nil || b != nil {
			w.t.Fatalf("invalid container state header %#x/%x: %v %v", p.ID, p.Data, a, b)
		}
		if window != 0 {
			return
		}
		w.state, w.stateSeen = state, true
		event.state = state
		if p.ID == server.IDPlayContainerSlot {
			var err error
			if event.slot, err = r.Short(); err != nil {
				w.t.Fatalf("invalid container slot header %x: %v", p.Data, err)
			}
		}
	case server.IDPlaySetPlayerInventory:
		playerSlot, err := r.VarInt()
		if err != nil {
			w.t.Fatalf("invalid player inventory slot header %x: %v", p.Data, err)
		}
		switch playerSlot {
		case 0, int32(dynamicBookSelected):
			event.slot = 36 + int16(playerSlot)
		case 40:
			event.slot = 45
		}
	default:
		return
	}
	switch event.slot {
	case 36, 36 + dynamicBookSelected, 45:
		event.payload = bytes.Clone(p.Data[len(p.Data)-r.Remaining():])
		stack, err := readSlotBB(r)
		if err != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid held inventory body %#x/%x: %v", p.ID, p.Data, err)
		}
		w.stacks[event.slot] = stack
	}
	w.events = append(w.events, event)
}

func (w *dynamicBookWire) checkOpen(label string, hand int32, seed dynamicBookSeed, lastState int32, first bool, pages ...map[string]any) {
	w.t.Helper()
	openAt := 0
	if first {
		openAt = 1
	}
	if len(w.events) != openAt+2 || w.events[openAt].id != server.IDPlayOpenBook ||
		w.events[openAt].hand != hand || w.events[openAt+1].id != server.IDPlayTagQueryCB {
		w.t.Fatalf("%s unexpected inventory and Open Book order: %+v", label, w.events)
	}
	wantState := (lastState + int32(openAt)) & 32767
	if w.state != wantState {
		w.t.Fatalf("%s window 0 state %d to %d, want %d", label, lastState, w.state, wantState)
	}
	if !first {
		return
	}
	slot := w.events[0]
	if slot.id != server.IDPlayContainerSlot || slot.slot != seed.menuSlot || slot.state != wantState {
		w.t.Fatalf("%s first packet = %+v, want window 0 slot %d state %d", label, slot, seed.menuSlot, wantState)
	}
	checkDynamicBookSlot(w.t, slot.payload, seed, pages)
}

func checkDynamicBookSlot(t *testing.T, payload []byte, seed dynamicBookSeed, pages []map[string]any) {
	t.Helper()
	r := protocol.NewPacketReader(payload)
	count, a := r.VarInt()
	item, b := r.VarInt()
	added, c := r.VarInt()
	removed, d := r.VarInt()
	component, e := r.VarInt()
	if err := errors.Join(a, b, c, d, e); err != nil ||
		count != 1 || item != world.ItemIDs["written_book"] || added != 1 || removed != 0 || component != 55 {
		t.Fatalf("invalid written book item and component header %x: %v", payload, err)
	}
	title, a := r.String()
	filteredTitlePresent, b := r.Bool()
	filteredTitle, c := r.String()
	author, d := r.String()
	generation, e := r.VarInt()
	pageCount, f := r.VarInt()
	if err := errors.Join(a, b, c, d, e, f); err != nil || title != seed.title || !filteredTitlePresent ||
		filteredTitle != seed.title+" filtered" || author != "Fixture" || generation != seed.generation || pageCount != int32(len(pages)) {
		t.Fatalf("invalid written book component metadata %x: %v", payload, err)
	}
	for i, page := range pages {
		raw, a := nbt.ReadUnnamed(pktReader{r})
		filteredPagePresent, b := r.Bool()
		filtered, c := nbt.ReadUnnamed(pktReader{r})
		if err := errors.Join(a, b, c); err != nil || !filteredPagePresent ||
			!reflect.DeepEqual(raw, page["raw"]) || !reflect.DeepEqual(filtered, page["filtered"]) {
			t.Fatalf("written book page %d: raw=%#v filtered=%#v present=%t err=%v, want %#v",
				i+1, raw, filtered, filteredPagePresent, err, page)
		}
	}
	if resolved, err := r.Bool(); err != nil || !resolved || r.Remaining() != 0 {
		t.Fatalf("written book resolved=%t bytesLeft=%d err=%v", resolved, r.Remaining(), err)
	}
}

func queryDynamicBookPlayer(t *testing.T, ctx context.Context, c *conformance.PlayClient, tx int32, observe func(conformance.Packet)) [3]map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(c.EntityID)
	if err := c.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p, err := c.WaitPacket(ctx, func(p conformance.Packet) bool {
		observe(p)
		return p.ID == server.IDPlayTagQueryCB
	})
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(p.Data)
	id, idErr := protocol.ReadVarInt(r)
	value, tagErr := nbt.ReadUnnamed(r)
	root, ok := value.(map[string]any)
	if idErr != nil || tagErr != nil || id != tx || !ok || r.Len() != 0 {
		t.Fatalf("invalid owner Tag Query id=%d want=%d tag=%T remaining=%d errors=%v %v", id, tx, value, r.Len(), idErr, tagErr)
	}
	if got := root["SelectedItemSlot"]; got != int32(dynamicBookSelected) {
		t.Fatalf("selected slot = %#v, want hotbar.%d", got, dynamicBookSelected)
	}
	var stored [3]map[string]any
	inventory, _ := root["Inventory"].(nbt.List)
	for _, item := range inventory.Items {
		entry, _ := item.(map[string]any)
		switch entry["Slot"] {
		case int8(0):
			stored[0] = entry
		case int8(dynamicBookSelected):
			stored[1] = entry
		}
	}
	equipment, _ := root["equipment"].(map[string]any)
	stored[2], _ = equipment["offhand"].(map[string]any)
	var books [3]map[string]any
	for i, it := range stored {
		seed := dynamicBookSeeds[i]
		components, _ := it["components"].(map[string]any)
		book, _ := components["minecraft:written_book_content"].(map[string]any)
		title, _ := book["title"].(map[string]any)
		if it["id"] != "minecraft:written_book" || it["count"] != nil && it["count"] != int32(1) ||
			title["raw"] != seed.title || title["filtered"] != seed.title+" filtered" ||
			book["author"] != "Fixture" || book["generation"] != seed.generation {
			t.Fatalf("owner %s book metadata changed: %#v", seed.inventorySlot, it)
		}
		books[i] = book
	}
	return books
}

func checkDynamicBookSeedPages(t *testing.T, books [3]map[string]any) {
	t.Helper()
	page := func(index int) map[string]any {
		pages, ok := books[index]["pages"].(nbt.List)
		if !ok || len(pages.Items) != 1 {
			t.Fatalf("invalid seeded pages in book %d: %#v", index, books[index]["pages"])
		}
		result, _ := pages.Items[0].(map[string]any)
		return result
	}
	if sentinel := page(0); sentinel["raw"] != "Never opened" || sentinel["filtered"] != "Unselected" {
		t.Fatalf("invalid sentinel page %#v", sentinel)
	}
	mainRaw, _ := page(1)["raw"].(map[string]any)
	mainFiltered, _ := page(1)["filtered"].(map[string]any)
	offRaw, _ := page(2)["raw"].(map[string]any)
	offFiltered, _ := page(2)["filtered"].(map[string]any)
	mainScore, _ := mainFiltered["score"].(map[string]any)
	offScore, _ := offRaw["score"].(map[string]any)
	if mainRaw["selector"] != "@s" || mainRaw["color"] != "aqua" || mainScore["name"] != "*" ||
		mainScore["objective"] != "book_value" || offScore["name"] != "#fixed" ||
		offScore["objective"] != "book_value" || offFiltered["selector"] != "@s" {
		t.Fatalf("dynamic seed components missing: selected=%#v offhand=%#v", page(1), page(2))
	}
}
