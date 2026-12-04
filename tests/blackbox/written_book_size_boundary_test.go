//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const (
	bookSizePlayer  = "BookSizeReader"
	bookSizeStorage = "booksize:probe"
	bookSizeTitle   = "Size probe"
	bookSizeFrames  = "BookSizeFrames"
	bookSizeSlot    = int16(36)
)

var bookSizeColors = [...]string{"red", "green", "blue", "gold"}

// TestWrittenBookExpansionBoundaryParity keeps the styled tree fixed while
// varying its text length and encoding across the measured refusal boundary.
func TestWrittenBookExpansionBoundaryParity(t *testing.T) {
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(bookSizePlayer)},
		func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(bookSizePlayer, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, bookSizePlayer)
			d := &movingBorderDriver{t: t, ctx: ctx, client: client}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, d.command("scoreboard objectives add "+bookSizeFrames+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+bookSizeFrames), "commands.scoreboard.objectives.display.set")
			probe := &bookSizeProbe{d: d, age: d.age()}
			probe.command("create parts list", "data merge storage "+bookSizeStorage+" {parts:[]}", "commands.data.storage.modified")

			for _, tc := range []struct {
				name, glyph             string
				count, pageWireNBT      int
				accepted, repeatRefused bool
			}{
				{"ascii_last_accepted", "x", 32641, 32769, true, false},
				{"ascii_first_refused", "x", 32642, 70, false, true},
				{"two_byte_bmp", "é", 32641, 65410, true, false},
				{"escaped_ascii_accepted", "\\", 16320, 16448, true, false},
				{"escaped_ascii_refused", "\\", 32641, 70, false, false},
			} {
				if !t.Run(tc.name, func(t *testing.T) {
					probe.d.t = t
					trial := probe.open(tc.glyph, tc.count, tc.repeatRefused)
					t.Logf("expanded page %+v", trial)
					if trial.accepted != tc.accepted || trial.pageWireNBT != tc.pageWireNBT {
						t.Fatalf("input count %d accepted=%t page NBT=%d, want %t and %d", tc.count, trial.accepted, trial.pageWireNBT, tc.accepted, tc.pageWireNBT)
					}
				}) {
					return
				}
			}
		})
	}
}

type bookSizeTrial struct {
	count, inputUTF8, inputUTF16, pageWireNBT, slotBytes, stateDelta int
	accepted                                                         bool
	order                                                            []string
}

type bookSizeProbe struct {
	d       *movingBorderDriver
	age     int64
	serial  int32
	fenceID int
}

func (p *bookSizeProbe) fence(label string, observe func(conformance.Packet)) {
	p.d.t.Helper()
	p.fenceID++
	ctx, cancel := context.WithTimeout(p.d.ctx, 15*time.Second)
	defer cancel()
	if err := compactSaveFence(ctx, p.d.client, fmt.Sprintf("book-size-%d-%s", p.fenceID, label), observe); err != nil {
		p.d.t.Fatalf("%s receipt: %v", label, err)
	}
}

func (p *bookSizeProbe) command(label, text, key string) {
	p.d.t.Helper()
	if err := p.d.client.Command(text); err != nil {
		p.d.t.Fatalf("%s command: %v", label, err)
	}
	seen := false
	p.fence("command", func(packet conformance.Packet) {
		if packet.ID != server.IDPlaySystemChatCB {
			return
		}
		got, _, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
		seen = seen || ok && got == key
	})
	if !seen {
		p.d.t.Fatalf("%s lacked %q receipt", label, key)
	}
}

func (p *bookSizeProbe) open(glyph string, count int, repeatRefused bool) bookSizeTrial {
	t, c := p.d.t, p.d.client
	t.Helper()
	p.serial++
	out := bookSizeTrial{count: count, inputUTF8: count * len(glyph), inputUTF16: count}
	if p.serial > 1 {
		p.command("clear parts", "data modify storage "+bookSizeStorage+" parts set value []", "commands.data.storage.modified")
	}
	var want [len(bookSizeColors)]string
	for i, color := range bookSizeColors {
		// Four parts keep every seed command below the command length cap
		// even when escaping an ASCII backslash doubles its source bytes.
		n := (i+1)*count/len(want) - i*count/len(want)
		want[i] = strings.Repeat(glyph, n)
		p.command("append styled part", fmt.Sprintf("data modify storage %s parts append value {text:%q,color:%q}", bookSizeStorage, want[i], color),
			"commands.data.storage.modified")
	}
	install := fmt.Sprintf(`item replace entity @s weapon.mainhand with minecraft:written_book[written_book_content={title:%q,author:"Fixture",generation:1,pages:[{raw:{selector:"@s"},filtered:{nbt:"parts[]",storage:%q,interpret:true,separator:""}}]}]`,
		bookSizeTitle, bookSizeStorage)
	state := int32(-1)
	if err := c.Command(install); err != nil {
		t.Fatal(err)
	}
	p.fence("install", func(packet conformance.Packet) {
		if n, _, ok := bookSizeHeldSlot(t, packet); ok {
			state = n
		}
	})
	if state < 0 {
		ctx, cancel := context.WithTimeout(p.d.ctx, 15*time.Second)
		_, err := c.WaitPacket(ctx, func(packet conformance.Packet) bool {
			n, _, ok := bookSizeHeldSlot(t, packet)
			if ok {
				state = n
			}
			return ok
		})
		cancel()
		if err != nil {
			t.Fatalf("initial window 0 slot 36 receipt: %v", err)
		}
	}
	before, flag := p.query(3*p.serial-2, nil)
	raw, rawOK := before["raw"].(map[string]any)
	filtered, filterOK := before["filtered"].(map[string]any)
	if flag != 0 || !rawOK || raw["selector"] != "@s" || !filterOK ||
		filtered["storage"] != bookSizeStorage || filtered["nbt"] != "parts[]" || filtered["interpret"] != int8(1) {
		t.Fatal("wrong unresolved seed page")
	}

	p.use(2*p.serial - 1)
	openIndex, slotIndex := -1, -1
	var slotPayload []byte
	observe := func(packet conformance.Packet) {
		switch packet.ID {
		case server.IDPlayOpenBook:
			if openIndex >= 0 || !bytes.Equal(packet.Data, []byte{0}) {
				t.Fatalf("wrong Open Book hand/body length %d or duplicate", len(packet.Data))
			}
			openIndex = len(out.order)
			out.order = append(out.order, "open")
		case server.IDPlayContainerSlot:
			n, payload, ok := bookSizeHeldSlot(t, packet)
			if !ok {
				return
			}
			if slotIndex >= 0 {
				t.Fatal("duplicate held slot update")
			}
			slotIndex = len(out.order)
			out.order = append(out.order, "slot")
			slotPayload = payload
			out.slotBytes = len(payload)
			out.stateDelta = int((n - state) & 32767)
		}
	}
	after, flag := p.query(3*p.serial-1, observe)
	out.order = append(out.order, "query")
	if openIndex < 0 || slotIndex < 0 {
		ctx, cancel := context.WithTimeout(p.d.ctx, 15*time.Second)
		_, err := c.WaitPacket(ctx, func(packet conformance.Packet) bool {
			observe(packet)
			return openIndex >= 0 && slotIndex >= 0
		})
		cancel()
		if err != nil {
			t.Fatalf("open or held slot receipt after input length %d: %v", count, err)
		}
	}
	p.fence("open", observe)
	if flag != 1 || out.stateDelta != 1 {
		t.Fatalf("input length %d resolved=%d state delta=%d", count, flag, out.stateDelta)
	}

	checkBookSizeSlot(t, slotPayload, after)
	out.accepted = !reflect.DeepEqual(before, after)
	if out.accepted {
		if slotIndex > openIndex || reflect.DeepEqual(before["raw"], after["raw"]) ||
			!reflect.DeepEqual(bookSizeVisibleParts(after["filtered"]), want[:]) {
			t.Fatalf("input length %d accepted with unexpected page metadata, visible parts or slot/Open Book order %v", count, out.order)
		}
	} else if openIndex > slotIndex {
		t.Fatalf("input length %d refused with slot before Open Book: %v", count, out.order)
	}
	var encoded bytes.Buffer
	if err := nbt.WriteUnnamed(&encoded, after["filtered"]); err != nil {
		t.Fatalf("serializing result page metadata: %v", err)
	}
	out.pageWireNBT = encoded.Len()
	if repeatRefused {
		p.repeat(after)
	}
	p.d.expectAge(p.age)
	return out
}

func bookSizeHeldSlot(t *testing.T, p conformance.Packet) (int32, []byte, bool) {
	t.Helper()
	if p.ID != server.IDPlayContainerSlot {
		return 0, nil, false
	}
	r := protocol.NewPacketReader(p.Data)
	window, a := r.VarInt()
	state, b := r.VarInt()
	slot, c := r.Short()
	if a != nil || b != nil || c != nil {
		t.Fatalf("malformed slot header, body size %d: %v %v %v", len(p.Data), a, b, c)
	}
	if window != 0 || slot != bookSizeSlot {
		return 0, nil, false
	}
	return state, p.Data[len(p.Data)-r.Remaining():], true
}

func (p *bookSizeProbe) use(sequence int32) {
	p.d.t.Helper()
	var use protocol.Buffer
	use.VarInt(0)
	use.VarInt(sequence)
	use.Float(0)
	use.Float(0)
	if err := p.d.client.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
		p.d.t.Fatal(err)
	}
}

func checkBookSizeSlot(t *testing.T, payload []byte, page map[string]any) {
	t.Helper()
	r := protocol.NewPacketReader(payload)
	count, a := r.VarInt()
	item, b := r.VarInt()
	added, c := r.VarInt()
	removed, d := r.VarInt()
	component, e := r.VarInt()
	title, f := r.String()
	filteredTitle, g := r.Bool()
	if err := errors.Join(a, b, c, d, e, f, g); err != nil || count != 1 ||
		item != world.ItemIDs["written_book"] || added != 1 || removed != 0 || component != 55 ||
		title != bookSizeTitle || filteredTitle {
		t.Fatalf("invalid published book header, body size %d: %v", len(payload), err)
	}
	author, a := r.String()
	generation, b := r.VarInt()
	pageCount, c := r.VarInt()
	raw, d := nbt.ReadUnnamed(pktReader{r})
	filteredPresent, e := r.Bool()
	filtered, f := nbt.ReadUnnamed(pktReader{r})
	resolved, g := r.Bool()
	if err := errors.Join(a, b, c, d, e, f, g); err != nil || author != "Fixture" ||
		generation != 1 || pageCount != 1 || !filteredPresent || !resolved ||
		r.Remaining() != 0 || !reflect.DeepEqual(raw, page["raw"]) || !reflect.DeepEqual(filtered, page["filtered"]) {
		t.Fatalf("published book differs from live resolved page, body size %d trailing %d error %v", len(payload), r.Remaining(), err)
	}
}

func (p *bookSizeProbe) repeat(first map[string]any) {
	t, c := p.d.t, p.d.client
	t.Helper()
	var opens, slots int
	var frame int32
	observe := func(packet conformance.Packet) {
		switch packet.ID {
		case server.IDPlayOpenBook:
			if !bytes.Equal(packet.Data, []byte{0}) {
				t.Fatal("repeat sent the wrong Open Book hand")
			}
			opens++
		case server.IDPlayContainerSlot:
			if _, _, ok := bookSizeHeldSlot(t, packet); ok {
				slots++
			}
		case server.IDPlayUpdateScore:
			r := protocol.NewPacketReader(packet.Data)
			name, a := r.String()
			objective, b := r.String()
			value, d := r.VarInt()
			if err := errors.Join(a, b, d); err != nil {
				t.Fatalf("repeat Play Time score: %v", err)
			}
			if name == bookSizePlayer && objective == bookSizeFrames && value > frame {
				frame = value
			}
		}
	}
	p.use(2 * p.serial)
	page, flag := p.query(3*p.serial, observe)
	// Allow the admitted player/menu pass to run after the query and
	// keep capturing any late slot refresh on this same owner stream.
	start := int32(0)
	ctx, cancel := context.WithTimeout(p.d.ctx, 15*time.Second)
	_, err := c.WaitPacket(ctx, func(packet conformance.Packet) bool {
		previous := frame
		observe(packet)
		if frame == previous {
			return false
		}
		if start == 0 {
			start = frame
		}
		return frame >= start+2
	})
	cancel()
	if err != nil {
		t.Fatalf("repeat admitted player frames: %v", err)
	}
	p.fence("repeat-open", observe)
	if flag != 1 || !reflect.DeepEqual(page, first) || opens != 1 || slots != 0 {
		t.Fatalf("repeat changed live page or receipts: flag=%d opens=%d slots=%d", flag, opens, slots)
	}
}

func (p *bookSizeProbe) query(tx int32, observe func(conformance.Packet)) (map[string]any, int8) {
	t, c := p.d.t, p.d.client
	t.Helper()
	var request protocol.Buffer
	request.VarInt(tx)
	request.VarInt(c.EntityID)
	if err := c.SendPacket(server.IDPlayEntityTagQuerySB, request.Bytes()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(p.d.ctx, 15*time.Second)
	defer cancel()
	packet, err := c.WaitPacket(ctx, func(packet conformance.Packet) bool {
		if observe != nil {
			observe(packet)
		}
		return packet.ID == server.IDPlayTagQueryCB
	})
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(packet.Data)
	id, idErr := protocol.ReadVarInt(r)
	tag, tagErr := nbt.ReadUnnamed(r)
	root, ok := tag.(map[string]any)
	if idErr != nil || tagErr != nil || !ok || id != tx || r.Len() != 0 {
		t.Fatalf("invalid owner Tag Query id=%d want=%d errors=%v %v trailing=%d", id, tx, idErr, tagErr, r.Len())
	}
	if root["SelectedItemSlot"] != int32(0) {
		t.Fatalf("selected slot %v, want 0", root["SelectedItemSlot"])
	}
	inventory, _ := root["Inventory"].(nbt.List)
	for _, entry := range inventory.Items {
		item, _ := entry.(map[string]any)
		if item["Slot"] != int8(0) {
			continue
		}
		components, _ := item["components"].(map[string]any)
		book, _ := components["minecraft:written_book_content"].(map[string]any)
		title, _ := book["title"].(map[string]any)
		pages, _ := book["pages"].(nbt.List)
		if item["id"] != "minecraft:written_book" || title["raw"] != bookSizeTitle || book["author"] != "Fixture" ||
			book["generation"] != int32(1) || pages.Elem != nbt.TagCompound || len(pages.Items) != 1 {
			t.Fatal("unexpected held book metadata")
		}
		page, ok := pages.Items[0].(map[string]any)
		if !ok || len(page) != 2 {
			t.Fatal("unexpected held page shape")
		}
		flag, _ := book["resolved"].(int8)
		return page, flag
	}
	t.Fatal("no held stack in owner Tag Query")
	return nil, 0
}

func bookSizeVisibleParts(value any) []string {
	var parts []string
	var visit func(any)
	visit = func(value any) {
		node, ok := value.(map[string]any)
		if !ok {
			return
		}
		if text, _ := node["text"].(string); text != "" {
			if len(parts) < len(bookSizeColors) && node["color"] == bookSizeColors[len(parts)] {
				parts = append(parts, text)
			} else {
				parts = append(parts, fmt.Sprintf("wrong color (%d runes)", utf8.RuneCountInString(text)))
			}
		}
		if siblings, ok := node["extra"].(nbt.List); ok {
			for _, child := range siblings.Items {
				visit(child)
			}
		}
	}
	visit(value)
	return parts
}
