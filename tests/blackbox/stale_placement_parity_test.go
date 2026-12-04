//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type stalePlacementLane struct {
	name, player, block, item string
	x, menu                   int32
	slotCount, result         int
	count                     int32
	stale                     bool
}

func TestStalePlacementParity(t *testing.T) {
	lanes := []stalePlacementLane{
		{"cartography/fresh", "CartPlaceFresh", "cartography_table", "paper", 1, 23, 39, 2, 4, false},
		{"cartography/stale", "CartPlaceStale", "cartography_table", "paper", 5, 23, 39, 2, 4, true},
		{"crafting/fresh", "CraftPlaceFresh", "crafting_table", "stone", 9, 12, 46, 0, 1, false},
		{"crafting/stale", "CraftPlaceStale", "crafting_table", "stone", 13, 12, 46, 0, 1, true},
	}
	names := make([]string, 0, len(lanes))
	for _, lane := range lanes {
		names = append(names, lane.player)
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
			t.Run(endpoint.name+"/"+lane.name, func(t *testing.T) {
				runStalePlacementParity(t, endpoint.addr, lane)
			})
		}
	}
}

func runStalePlacementParity(t *testing.T, addr string, lane stalePlacementLane) {
	t.Helper()
	const input = 1
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, lane.player)
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	x := lane.x
	movingBorderReply(t, d.command(fmt.Sprintf("fill %d 161 6 %d 161 11 minecraft:dirt", x-1, x+1)), "commands.fill.success")
	placeNoteUsePlayer(t, ctx, c, [3]float64{float64(x) + .5, 162, 9.5})
	at := fmt.Sprintf("%d 162 8 minecraft:%s", x, lane.block)
	movingBorderReply(t, d.command("setblock "+at), "commands.setblock.success")
	noteUseCondition(t, &d, "if block "+at+" if entity @s[gamemode=survival]")
	seedName := "minecraft:" + lane.item
	seed := noteUseStack{Item: seedName, Count: lane.count}
	sentinel := noteUseStack{Item: "minecraft:stick", Count: 2}
	for i, stack := range [2]noteUseStack{seed, sentinel} {
		command := fmt.Sprintf("item replace entity @s hotbar.%d with %s %d", i, stack.Item, stack.Count)
		movingBorderReply(t, d.command(command), "commands.item.entity.set.success.single")
	}

	source := lane.slotCount - 9
	wantSeed := recipeDisplacementStack(seed.Item, seed.Count)
	wantSentinel := recipeDisplacementStack(sentinel.Item, sentinel.Count)
	wantResult := "-"
	if lane.block == "crafting_table" {
		wantResult = recipeDisplacementStack("minecraft:stone_button", 1)
	}
	w := stalePlacementWire{t: t, size: lane.slotCount, source: source, result: lane.result}
	if got := w.ownerStock(ctx, c, 901); got != ([2]noteUseStack{seed, sentinel}) {
		t.Fatalf("typed stock before opening = %v", got)
	}

	const sequence = 850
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
	if err := c.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, ctx, c, "physical table open, full contents, and exact block ACK", func(p conformance.Packet) bool {
		w.read(p)
		return w.window > 0 && w.full > 0 && w.ack == sequence
	})
	noteUseFence(t, ctx, c, "stale-placement-open", w.read)
	if w.kind != lane.menu || w.slots[source] != wantSeed || w.slots[source+1] != wantSentinel ||
		w.slots[input] != "-" || w.slots[lane.result] != "-" || w.cursor != "-" {
		t.Fatalf("unexpected opening window=%d type=%d slots=%v cursor=%s", w.window, w.kind, w.slots[:w.size], w.cursor)
	}
	openState := w.state
	sendStaleCollectClick(t, c, w.window, openState, int16(source), 0)
	waitNoteUsePacket(t, ctx, c, "current source pickup, typed cursor, and changed active revision", func(p conformance.Packet) bool {
		w.read(p)
		return w.state != openState && w.slots[source] == "-" && w.cursor == wantSeed
	})
	if got := w.ownerStock(ctx, c, 902); got != ([2]noteUseStack{{}, sentinel}) {
		t.Fatalf("typed stock after the real source pickup = %v", got)
	}
	noteUseFence(t, ctx, c, "stale-placement-cursor-seeded", w.read)
	current := w.state
	if current == openState || w.slots[source] != "-" || w.slots[source+1] != wantSentinel || w.cursor != wantSeed ||
		w.slots[input] != "-" || w.slots[lane.result] != "-" {
		t.Fatalf("invalid seed: previous=%d current=%d slots=%v cursor=%s", openState, current, w.slots[:w.size], w.cursor)
	}
	prior := w.slots

	sent := current
	if lane.stale {
		sent = openState
	}
	w.events, w.full = nil, 0
	sendStaleCollectClick(t, c, w.window, sent, input, 0)
	from, to := waitNotePlaybackTicks(t, ctx, c, 4, w.read)
	stock := w.ownerStock(ctx, c, 903)
	noteUseFence(t, ctx, c, "stale-placement-after-one-click", w.read)
	t.Logf("window=%d previous=%d current=%d sent=%d final=%d world=%d->%d cursor_wire=%s typed_stock=%v slots=%v receipts=%v",
		w.window, openState, current, sent, w.state, from, to, w.cursor, stock, w.slots[:w.size], w.events)
	if stock != ([2]noteUseStack{{}, sentinel}) {
		t.Fatalf("placement changed player storage: %v", stock)
	}
	wantSlots := prior
	wantSlots[input], wantSlots[lane.result] = wantSeed, wantResult
	if w.slots != wantSlots || w.cursor != "-" && (lane.stale || w.cursor != wantSeed) {
		t.Fatalf("typed placement state: slots=%v cursor=%s, want slots=%v and an empty live cursor",
			w.slots[:w.size], w.cursor, wantSlots[:w.size])
	}
	next, second := (current+1)&32767, (current+2)&32767
	wantSlot := func(state int32, slot int, item string) string {
		return fmt.Sprintf("slot(window=%d state=%d index=%d item=%s)", w.window, state, slot, item)
	}
	wantFull := func(state int32) string {
		return fmt.Sprintf("full(window=%d state=%d size=%d input=%s result=%s source=- cursor=-)",
			w.window, state, lane.slotCount, wantSeed, wantResult)
	}
	const ownerReceipt = "owner-tag(transaction=903)"
	craft := lane.block == "crafting_table"
	switch {
	case lane.stale && craft:
		want := []string{wantSlot(next, lane.result, wantResult), wantFull(second), ownerReceipt}
		if w.state != second || !slices.Equal(w.events, want) {
			t.Errorf("stale crafting state=%d receipts=%v, want %d and %v", w.state, w.events, second, want)
		}
	case lane.stale:
		want := []string{wantFull(next), ownerReceipt}
		if w.state != next || !slices.Equal(w.events, want) {
			t.Errorf("stale cartography state=%d receipts=%v, want %d and %v", w.state, w.events, next, want)
		}
	case craft:
		perSlot := []string{wantSlot(next, lane.result, wantResult), wantSlot(second, input, wantSeed), ownerReceipt}
		batched := []string{wantSlot(next, input, wantSeed), wantSlot(next, lane.result, wantResult), "cursor(-)", ownerReceipt}
		if !(w.state == second && slices.Equal(w.events, perSlot) || w.state == next && slices.Equal(w.events, batched)) {
			t.Errorf("current crafting state=%d receipts=%v, want either measured current sequence %v or %v",
				w.state, w.events, perSlot, batched)
		}
	default:
		slot := wantSlot(next, input, wantSeed)
		delta := []string{slot, ownerReceipt}
		withCursor := []string{slot, "cursor(-)", ownerReceipt}
		if w.state != next || !slices.Equal(w.events, delta) && !slices.Equal(w.events, withCursor) {
			t.Errorf("current cartography state=%d receipts=%v, want %d and %v or %v", w.state, w.events, next, delta, withCursor)
		}
	}

	// A current click can suppress the accurately predicted empty cursor.
	noteUseCondition(t, &d, "unless items entity @s player.cursor "+seedName)
	before := w.state
	sendStaleCollectClick(t, c, w.window, before, input, 0)
	waitNoteUsePacket(t, ctx, c, "current retrieval of real menu input", func(p conformance.Packet) bool {
		w.read(p)
		return w.state != before && w.slots[input] == "-" && w.slots[lane.result] == "-" && w.cursor == wantSeed
	})
	noteUseFence(t, ctx, c, "stale-placement-retrieved", w.read)
	if w.slots != prior || w.cursor != wantSeed {
		t.Fatalf("current retrieval did not restore the seeded menu: slots=%v cursor=%s", w.slots[:w.size], w.cursor)
	}
}

type stalePlacementWire struct {
	t                        *testing.T
	size, source, result     int
	window, state, kind, ack int32
	slots                    [46]string
	cursor                   string
	full                     int
	events                   []string
}

func (w *stalePlacementWire) read(p conformance.Packet) {
	w.t.Helper()
	r := protocol.NewPacketReader(p.Data)
	item := func() string {
		stack, err := readSlotBB(r)
		if err != nil {
			w.t.Fatalf("invalid menu item in %#x: %v", p.ID, err)
		}
		return stackKey(stack)
	}
	switch p.ID {
	case server.IDPlayBlockChangedAck:
		seq, err := r.VarInt()
		if err != nil {
			w.t.Fatalf("invalid use ACK %x", p.Data)
		}
		w.ack = seq
	case server.IDPlayOpenScreen:
		window, a := r.VarInt()
		kind, b := r.VarInt()
		_, c := nbt.ReadUnnamed(pktReader{r})
		if a != nil || b != nil || c != nil || window <= 0 || w.window != 0 {
			w.t.Fatalf("invalid or unexpected Open Screen packet %x", p.Data)
		}
		w.window, w.kind = window, kind
	case server.IDPlayContainerContent, server.IDPlayContainerSlot:
		window, a := r.VarInt()
		state, b := r.VarInt()
		if a != nil || b != nil || state < 0 || state > 32767 || window != 0 && window != w.window {
			w.t.Fatalf("invalid menu state packet %#x: %x", p.ID, p.Data)
		}
		if window == 0 {
			w.events = append(w.events, fmt.Sprintf("player menu %#x %x", p.ID, p.Data))
			return
		}
		w.state = state
		if p.ID == server.IDPlayContainerContent {
			size, err := r.VarInt()
			if err != nil || int(size) != w.size {
				w.t.Fatalf("invalid active content size %d: %x", size, p.Data)
			}
			for i := range w.slots[:w.size] {
				w.slots[i] = item()
			}
			w.cursor = item()
			w.full++
			w.events = append(w.events, fmt.Sprintf("full(window=%d state=%d size=%d input=%s result=%s source=%s cursor=%s)",
				window, state, size, w.slots[1], w.slots[w.result], w.slots[w.source], w.cursor))
		} else {
			slot, err := r.Short()
			if err != nil || slot < 0 || int(slot) >= w.size {
				w.t.Fatalf("invalid active slot in %x", p.Data)
			}
			w.slots[slot] = item()
			w.events = append(w.events, fmt.Sprintf("slot(window=%d state=%d index=%d item=%s)", window, state, slot, w.slots[slot]))
		}
	case server.IDPlaySetCarriedItem:
		w.cursor = item()
		w.events = append(w.events, "cursor("+w.cursor+")")
	case server.IDPlaySetPlayerInventory, server.IDPlayContainerProperty, 0x3f:
		w.events = append(w.events, fmt.Sprintf("packet(%#x %x)", p.ID, p.Data))
		return
	case server.IDPlayContainerClose:
		window, err := r.VarInt()
		if err != nil || window != 0 && window == w.window {
			w.t.Fatalf("malformed close or server closed the active menu: %x", p.Data)
		}
		w.events = append(w.events, fmt.Sprintf("close(window=%d)", window))
	default:
		return
	}
	if r.Remaining() != 0 {
		w.t.Fatalf("trailing data in menu packet %#x: %x", p.ID, p.Data)
	}
}

func (w *stalePlacementWire) ownerStock(ctx context.Context, c *conformance.PlayClient, tx int32) [2]noteUseStack {
	w.t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(c.EntityID)
	if err := c.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		w.t.Fatal(err)
	}
	p := waitNoteUsePacket(w.t, ctx, c, "typed player stock transaction", func(p conformance.Packet) bool {
		w.read(p)
		return p.ID == server.IDPlayTagQueryCB
	})
	r := protocol.NewPacketReader(p.Data)
	id, a := r.VarInt()
	value, b := nbt.ReadUnnamed(pktReader{r})
	root, ok := value.(map[string]any)
	list, listOK := root["Inventory"].(nbt.List)
	if a != nil || b != nil || !ok || !listOK || id != tx || r.Remaining() != 0 ||
		list.Elem != nbt.TagCompound || root["SelectedItemSlot"] != int32(0) {
		w.t.Fatalf("invalid typed player stock %d: tag=%#v packet=%x", tx, value, p.Data)
	}
	var stock [2]noteUseStack
	for _, entry := range list.Items {
		stack, valid := entry.(map[string]any)
		slot, slotOK := stack["Slot"].(int8)
		item, itemOK := stack["id"].(string)
		count, countOK := stack["count"].(int32)
		if stack["count"] == nil {
			count, countOK = 1, true
		}
		if !valid || !slotOK || !itemOK || !countOK || slot < 0 || int(slot) >= len(stock) ||
			count < 1 || stock[slot].Count != 0 {
			w.t.Fatalf("invalid typed stock entry %#v", entry)
		}
		stock[slot] = noteUseStack{Item: item, Count: count}
	}
	w.events = append(w.events, fmt.Sprintf("owner-tag(transaction=%d)", tx))
	return stock
}
