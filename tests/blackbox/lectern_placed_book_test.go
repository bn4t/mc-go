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
	"mc-go/internal/world"
)

// TestLecternPlacedBookResolutionParity checks neutral text resolution
// on placement and the same typed book in another player's reading menu.
func TestLecternPlacedBookResolutionParity(t *testing.T) {
	const placerName, readerName = "LecternWriter", "LecternReader"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(placerName, readerName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(placerName, 4)
			s.SetOpLevel(readerName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, address string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			placer := compactSaveOpen(t, ctx, endpoint.address, 776, placerName)
			reader := compactSaveOpen(t, ctx, endpoint.address, 776, readerName)
			d := movingBorderDriver{t: t, ctx: ctx, client: placer}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, placer, [3]float64{7.5, 162, 9.5})
			placeNoteUsePlayer(t, ctx, reader, [3]float64{8.5, 162, 10.5})
			movingBorderReply(t, d.command("scoreboard objectives add lect_book dummy"), "commands.scoreboard.objectives.add.success")

			for i, lane := range []struct {
				name, pages string
				dynamic     bool
				want        map[string]any
			}{
				{
					name:  "Literal control",
					pages: `[{raw:"Literal page",filtered:"Filtered literal"}]`,
					want:  map[string]any{"raw": "Literal page", "filtered": "Filtered literal"},
				},
				{
					name:    "Dynamic book",
					pages:   `[{raw:{selector:"@s",color:"aqua",extra:[{text:" / "},{score:{name:"#fixed",objective:"lect_book"}}]},filtered:{score:{name:"*",objective:"lect_book"}}}]`,
					dynamic: true,
					want: map[string]any{
						"raw": map[string]any{
							"text": "", "color": "aqua", "extra": nbt.List{Elem: nbt.TagString, Items: []any{" / ", "-7"}},
						},
						"filtered": "",
					},
				},
			} {
				t.Run(lane.name, func(t *testing.T) {
					d := movingBorderDriver{t: t, ctx: ctx, client: placer}
					pos := [3]int32{int32(6 + i), 162, 8}
					coords := fmt.Sprintf("%d %d %d", pos[0], pos[1], pos[2])
					movingBorderReply(t, d.command("setblock "+coords+" minecraft:lectern[facing=north,has_book=false,powered=false]"), "commands.setblock.success")
					noteUseCondition(t, &d, "if block "+coords+" minecraft:lectern[has_book=false,powered=false]")
					tx := int32(40 + 10*i)
					if empty := queryPlacedLecternTag(t, ctx, placer, &pos, tx, nil); empty["Book"] != nil {
						t.Fatalf("starting lectern already owns a book: %#v", empty)
					}

					setScores := func(placerScore, readerScore, fixed int32) {
						for _, row := range []struct {
							holder string
							value  int32
						}{{placerName, placerScore}, {readerName, readerScore}, {"#fixed", fixed}} {
							set := fmt.Sprintf("scoreboard players set %s lect_book %d", row.holder, row.value)
							movingBorderReply(t, d.command(set), "commands.scoreboard.players.set.success.single")
							get := fmt.Sprintf("scoreboard players get %s lect_book", row.holder)
							if got := readEndReturnInteger(t, &d, get, "commands.scoreboard.players.get.success"); got != row.value {
								t.Fatalf("%s score=%d, want %d", row.holder, got, row.value)
							}
						}
					}
					if lane.dynamic {
						setScores(17, 29, -7)
					}
					seed := dynamicBookSeed{
						inventorySlot: "weapon.mainhand", menuSlot: 36, title: lane.name, generation: 1, pages: lane.pages,
					}
					held := seedWrittenHotbarBook(t, ctx, placer, seed)
					before := queryWrittenHotbarBook(t, ctx, placer, tx+1, seed, held.read)
					checkUnresolvedLecternBook(t, before, lane.dynamic)
					waitNoteUseTicks(&d)
					noteUseFence(t, ctx, reader, fmt.Sprintf("lectern-setup-%d", i), nil)

					placed, owner, watcher := capturePlacedBookUse(t, ctx, placer, reader, pos, int32(100+2*i), tx+2)
					playerTag := queryPlacedLecternTag(t, ctx, placer, nil, tx+3, owner.read)
					inv, _ := playerTag["Inventory"].(nbt.List)
					for _, item := range inv.Items {
						slot, _ := item.(map[string]any)
						if slot["Slot"] == int8(0) {
							t.Fatalf("survival placement left a stack in the selected hand: %#v", slot)
						}
					}
					placedBook := placedLecternBook(t, placed, seed.title, lane.want)
					noteUseCondition(t, &d, "if block "+coords+" minecraft:lectern[has_book=true,powered=false]")
					t.Logf("placement owner=%v watcher=%v", owner.events, watcher.events)
					t.Logf("placed tag page=%#v resolved=%#v typed pages=%#v", placed["Page"], placedBook["resolved"], placedBook["pages"])
					if owner.window != 0 {
						closePlacedBookMenu(t, placer, owner.window)
					}

					// A distinct reader opens the placed book after all
					// candidate score sources have changed.
					if lane.dynamic {
						setScores(23, 31, -19)
					}
					noteUseFence(t, ctx, reader, fmt.Sprintf("lectern-reader-ready-%d", i), nil)
					opened, openReader, openWatcher := capturePlacedBookUse(t, ctx, reader, placer, pos, int32(101+2*i), tx+4)
					if openReader.window <= 0 || openReader.menu != 17 ||
						!reflect.DeepEqual(openReader.title, map[string]any{"translate": "container.lectern"}) ||
						openReader.bookWindow != openReader.window || openReader.pageWindow != openReader.window || openReader.page != 0 {
						t.Fatalf("reader menu, book slot or page property missing for %s: %v", seed.title, openReader.events)
					}
					checkDynamicBookSlot(t, openReader.bookPayload, seed, []map[string]any{lane.want})
					openedBook := placedLecternBook(t, opened, seed.title, lane.want)
					if !reflect.DeepEqual(placedBook, openedBook) {
						t.Fatalf("reading changed the resolved book from %#v to %#v", placedBook, openedBook)
					}
					t.Logf("reader open owner=%v watcher=%v", openReader.events, openWatcher.events)
					t.Logf("opened tag page=%#v resolved=%#v typed pages=%#v", opened["Page"], openedBook["resolved"], openedBook["pages"])
					closePlacedBookMenu(t, reader, openReader.window)
				})
			}
		})
	}
}

func checkUnresolvedLecternBook(t *testing.T, book map[string]any, dynamic bool) {
	t.Helper()
	if flag := book["resolved"]; flag != nil && flag != int8(0) {
		t.Fatalf("initial held book already resolved: %#v", book)
	}
	pages, ok := book["pages"].(nbt.List)
	if !ok || pages.Elem != nbt.TagCompound || len(pages.Items) != 1 {
		t.Fatalf("invalid held book pages %#v", book["pages"])
	}
	page, _ := pages.Items[0].(map[string]any)
	if !dynamic {
		if !reflect.DeepEqual(page, map[string]any{"raw": "Literal page", "filtered": "Filtered literal"}) {
			t.Fatalf("invalid literal control %#v", page)
		}
		return
	}
	raw, _ := page["raw"].(map[string]any)
	filtered, _ := page["filtered"].(map[string]any)
	extras, _ := raw["extra"].(nbt.List)
	wantFixed := map[string]any{"score": map[string]any{"name": "#fixed", "objective": "lect_book"}}
	wantWildcard := map[string]any{"score": map[string]any{"name": "*", "objective": "lect_book"}}
	if raw["selector"] != "@s" || raw["color"] != "aqua" || len(extras.Items) != 2 ||
		!reflect.DeepEqual(extras.Items[1], wantFixed) || !reflect.DeepEqual(filtered, wantWildcard) {
		t.Fatalf("invalid dynamic seed page %#v", page)
	}
}

func placedLecternBook(t *testing.T, tag map[string]any, title string, wantPage map[string]any) map[string]any {
	t.Helper()
	stack, _ := tag["Book"].(map[string]any)
	components, _ := stack["components"].(map[string]any)
	book, _ := components["minecraft:written_book_content"].(map[string]any)
	titles, _ := book["title"].(map[string]any)
	if stack["id"] != "minecraft:written_book" || stack["count"] != nil && stack["count"] != int32(1) ||
		titles["raw"] != title || titles["filtered"] != title+" filtered" || book["author"] != "Fixture" ||
		book["generation"] != int32(1) {
		t.Fatalf("invalid placed book metadata %#v", tag)
	}
	wantPages := nbt.List{Elem: nbt.TagCompound, Items: []any{wantPage}}
	if tag["Page"] != int32(0) || book["resolved"] != int8(1) || !reflect.DeepEqual(book["pages"], wantPages) {
		t.Fatalf("lectern page=%#v resolved=%#v pages=%#v, want resolved page 0 with %#v",
			tag["Page"], book["resolved"], book["pages"], wantPages)
	}
	return book
}

func capturePlacedBookUse(t *testing.T, ctx context.Context, actor, viewer *conformance.PlayClient, pos [3]int32, sequence, transaction int32) (map[string]any, *lecternPlacedBookWire, *lecternPlacedBookWire) {
	t.Helper()
	owner := &lecternPlacedBookWire{t: t, pos: pos}
	watcher := &lecternPlacedBookWire{t: t, pos: pos}
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(pos[0], pos[1], pos[2])
	use.VarInt(1)
	use.Float(0.5)
	use.Float(1)
	use.Float(0.5)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(sequence)
	if err := actor.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, ctx, actor, fmt.Sprintf("lectern use acknowledgment %d", sequence), func(p conformance.Packet) bool {
		owner.read(p)
		return owner.ack == sequence
	})
	tag := queryPlacedLecternTag(t, ctx, actor, &pos, transaction, owner.read)
	waitNotePlaybackTicks(t, ctx, actor, 4, owner.read)
	noteUseFence(t, ctx, viewer, fmt.Sprintf("lectern-watch-%d", sequence), watcher.read)
	return tag, owner, watcher
}

func closePlacedBookMenu(t *testing.T, c *conformance.PlayClient, window int32) {
	t.Helper()
	var packet protocol.Buffer
	packet.VarInt(window)
	if err := c.SendPacket(server.IDPlayCloseContainerSB, packet.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func queryPlacedLecternTag(t *testing.T, ctx context.Context, c *conformance.PlayClient, pos *[3]int32, transaction int32, observe func(conformance.Packet)) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	id := int32(server.IDPlayEntityTagQuerySB)
	if pos == nil {
		query.VarInt(c.EntityID)
	} else {
		id = server.IDPlayBlockEntityTagQuerySB
		query.Position(pos[0], pos[1], pos[2])
	}
	if err := c.SendPacket(id, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	packet := waitNoteUsePacket(t, ctx, c, fmt.Sprintf("lectern source query %d", transaction), func(p conformance.Packet) bool {
		if observe != nil {
			observe(p)
		}
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	got, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	tag, ok := value.(map[string]any)
	if a != nil || b != nil || got != transaction || !ok || r.Len() != 0 {
		t.Fatalf("invalid lectern source query txn=%d want=%d type=%T remaining=%d errors=%v/%v",
			got, transaction, value, r.Len(), a, b)
	}
	return tag
}

type lecternPlacedBookWire struct {
	t                      *testing.T
	pos                    [3]int32
	events                 []string
	window, menu, ack      int32
	title                  any
	bookWindow, pageWindow int32
	bookPayload            []byte
	page                   int16
}

func (w *lecternPlacedBookWire) read(p conformance.Packet) {
	w.t.Helper()
	r := protocol.NewPacketReader(p.Data)
	ids := server.LatestVersion().IDs
	var event string
	switch p.ID {
	case server.IDPlayBlockChangedAck:
		sequence, err := r.VarInt()
		if err != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid use acknowledgment %x", p.Data)
		}
		w.ack = sequence
		event = fmt.Sprintf("ack(%d)", sequence)
	case server.IDPlayBlockUpdateCB, ids.PlaySectionBlocksUpdate:
		for _, state := range appendNoteUseUpdate(w.t, nil, p, w.pos) {
			name, _ := world.StateOwner(state)
			w.events = append(w.events, fmt.Sprintf("state(%s %v)", name, world.BlockProperties(state)))
		}
	case ids.PlayBlockEntityData:
		x, y, z, a := r.Position()
		kind, b := r.VarInt()
		if a != nil || b != nil {
			w.t.Fatalf("invalid block entity packet %x", p.Data)
		}
		if [3]int32{x, y, z} == w.pos {
			tag, err := nbt.ReadUnnamed(pktReader{r})
			if err != nil || r.Remaining() != 0 {
				w.t.Fatalf("invalid lectern block entity tag %x", p.Data)
			}
			event = fmt.Sprintf("block tag(type=%d data=%#v)", kind, tag)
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
	case server.IDPlayOpenBook:
		hand, err := r.VarInt()
		if err != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid Open Book %x", p.Data)
		}
		event = fmt.Sprintf("open book(hand=%d)", hand)
	case server.IDPlayContainerContent:
		window, a := r.VarInt()
		state, b := r.VarInt()
		count, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			w.t.Fatalf("invalid container content header %x", p.Data)
		}
		event = fmt.Sprintf("contents(window=%d state=%d slots=%d)", window, state, count)
		if window != 0 && count > 0 {
			item := w.readBookSlot(window, r, p)
			event += fmt.Sprintf(" book=%s", item.BookWritten)
		}
	case server.IDPlayContainerSlot:
		window, a := r.VarInt()
		state, b := r.VarInt()
		slot, c := r.Short()
		if a != nil || b != nil || c != nil {
			w.t.Fatalf("invalid container slot header %x", p.Data)
		}
		if window == 0 && slot == 36 || window != 0 && slot == 0 {
			var item server.ItemStack
			if window == 0 {
				item = w.readSlot(r, p)
			} else {
				item = w.readBookSlot(window, r, p)
			}
			event = fmt.Sprintf("slot(window=%d state=%d slot=%d count=%d book=%s)", window, state, slot, item.Count, item.BookWritten)
		}
	case server.IDPlaySetPlayerInventory:
		slot, err := r.VarInt()
		if err != nil {
			w.t.Fatalf("invalid player inventory slot %x", p.Data)
		}
		if slot == 0 {
			item := w.readSlot(r, p)
			event = fmt.Sprintf("player inventory(slot=%d count=%d book=%s)", slot, item.Count, item.BookWritten)
		}
	case server.IDPlayContainerProperty:
		window, a := r.VarInt()
		property, b := r.Short()
		value, c := r.Short()
		if a != nil || b != nil || c != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid lectern property %x", p.Data)
		}
		if property == 0 {
			w.pageWindow, w.page = window, value
		}
		event = fmt.Sprintf("property(window=%d id=%d value=%d)", window, property, value)
	case server.IDPlayTagQueryCB:
		if transaction, err := r.VarInt(); err == nil {
			event = fmt.Sprintf("tag query(id=%d)", transaction)
		}
	}
	if event != "" {
		w.events = append(w.events, event)
	}
}

func (w *lecternPlacedBookWire) readBookSlot(window int32, r *protocol.PacketReader, p conformance.Packet) server.ItemStack {
	w.t.Helper()
	start := len(p.Data) - r.Remaining()
	item := w.readSlot(r, p)
	w.bookWindow = window
	w.bookPayload = bytes.Clone(p.Data[start : len(p.Data)-r.Remaining()])
	return item
}

func (w *lecternPlacedBookWire) readSlot(r *protocol.PacketReader, p conformance.Packet) server.ItemStack {
	w.t.Helper()
	item, err := readSlotBB(r)
	if err != nil {
		w.t.Fatalf("invalid lectern book slot id=%#x body=%x: %v", p.ID, p.Data, err)
	}
	return item
}
