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

const staleCollectMenuSize = 63

// TestStaleChestCollectParity checks collection and full reconciliation
// from the previous authoritative state of a still-open chest.
func TestStaleChestCollectParity(t *testing.T) {
	const freshPlayer, stalePlayer = "CollectFresh", "CollectStale"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(freshPlayer, stalePlayer)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(freshPlayer, 4)
			s.SetOpLevel(stalePlayer, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, lane := range []struct {
			name, player string
			x            int32
			stale        bool
		}{{"fresh", freshPlayer, 7, false}, {"stale", stalePlayer, 9, true}} {
			t.Run(endpoint.name+"/"+lane.name, func(t *testing.T) {
				runStaleChestCollect(t, endpoint.addr, lane.player, lane.x, lane.stale)
			})
		}
	}
}

func runStaleChestCollect(t *testing.T, addr, player string, x int32, stale bool) {
	t.Helper()
	const seedSlot, clickSlot, sentinelSlot = 54, 2, 7
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, player)
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command(fmt.Sprintf("fill %d 161 6 %d 161 11 minecraft:stone", x-1, x+1)), "commands.fill.success")
	placeNoteUsePlayer(t, ctx, c, [3]float64{float64(x) + .5, 162, 10.5})
	pos := [3]int32{x, 162, 8}
	block := fmt.Sprintf("%d %d %d", pos[0], pos[1], pos[2])
	movingBorderReply(t, d.command("setblock "+block+" minecraft:chest[facing=north,type=single]"), "commands.setblock.success")
	for _, slot := range []int{1, 11, 25} {
		command := fmt.Sprintf("item replace block %s container.%d with minecraft:stick 4", block, slot)
		movingBorderReply(t, d.command(command), "commands.item.block.set.success")
	}
	movingBorderReply(t, d.command(fmt.Sprintf("item replace block %s container.%d with minecraft:stone 3", block, sentinelSlot)),
		"commands.item.block.set.success")
	movingBorderReply(t, d.command("item replace entity @s hotbar.0 with minecraft:stick 1"), "commands.item.entity.set.success.single")

	priorBlock := map[int8]noteUseStack{
		1: {"minecraft:stick", 4}, 11: {"minecraft:stick", 4}, 25: {"minecraft:stick", 4},
		sentinelSlot: {"minecraft:stone", 3},
	}
	collectedBlock := map[int8]noteUseStack{sentinelSlot: priorBlock[sentinelSlot]}
	stick := func(count int32) string {
		return stackKey(server.ItemStack{ID: world.ItemIDs["stick"], Count: count})
	}
	stone := stackKey(server.ItemStack{ID: world.ItemIDs["stone"], Count: 3})

	w := &staleCollectWire{t: t}
	const useSequence = 120
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(pos[0], pos[1], pos[2])
	use.VarInt(1)
	use.Float(.5)
	use.Float(.875)
	use.Float(.5)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(useSequence)
	if err := c.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, ctx, c, "chest screen, complete opening contents, and use ACK", func(p conformance.Packet) bool {
		w.read(p)
		return w.window > 0 && len(w.fullStates) > 0 && w.ack == useSequence
	})
	noteUseFence(t, ctx, c, "collect-open", w.read)
	window, previous := w.window, w.state
	if w.menu != 2 || previous < 0 || w.cursor != "-" || w.slots[seedSlot] != stick(1) || w.slots[clickSlot] != "-" ||
		w.slots[1] != stick(4) || w.slots[11] != stick(4) || w.slots[25] != stick(4) || w.slots[sentinelSlot] != stone {
		t.Fatalf("invalid opening chest projection: window=%d menu=%d state=%d contents=%v cursor=%s", window, w.menu, previous, w.slots, w.cursor)
	}

	w.events = nil
	sendStaleCollectClick(t, c, window, previous, seedSlot, 0)
	waitNoteUsePacket(t, ctx, c, "current seed slot, cursor, and state", func(p conformance.Packet) bool {
		w.read(p)
		return w.state != previous && w.slots[seedSlot] == "-" && w.cursor == stick(1)
	})
	before := w.block(ctx, c, pos, 130)
	noteUseFence(t, ctx, c, "collect-seeded", w.read)
	current := w.state
	if current < 0 || current == previous || w.window != window || w.slots[seedSlot] != "-" || w.slots[clickSlot] != "-" ||
		w.cursor != stick(1) || w.slots[1] != stick(4) || w.slots[11] != stick(4) || w.slots[25] != stick(4) ||
		w.slots[sentinelSlot] != stone || !reflect.DeepEqual(before, priorBlock) {
		t.Fatalf("invalid authoritative seed setup: previous=%d current=%d block=%v packets=%v", previous, current, before, w.events)
	}
	t.Logf("seed menu=%d previous=%d current=%d block=%v packets=%v", window, previous, current, before, w.events)

	sent := current
	if stale {
		sent = previous
	}
	wantSlots := w.slots
	for _, slot := range []int{1, 11, 25} {
		wantSlots[slot] = "-"
	}
	w.events = nil
	w.fullStates = nil
	w.slotUpdates = nil
	w.cursorUpdates = nil
	sendStaleCollectClick(t, c, window, sent, clickSlot, 6)
	waitNotePlaybackTicks(t, ctx, c, 4, w.read)
	after := w.block(ctx, c, pos, 131)
	noteUseFence(t, ctx, c, "collect-after", w.read)
	t.Logf("collect menu=%d current=%d sent=%d final=%d cursor=%s block=%v packets=%v",
		window, current, sent, w.state, w.cursor, after, w.events)
	if !reflect.DeepEqual(after, collectedBlock) {
		t.Errorf("live chest after collect=%v, want %v", after, collectedBlock)
	}
	wantCursor := stick(13)
	if w.window != window || w.cursor != wantCursor || w.slots != wantSlots {
		t.Errorf("current menu after collect: menu=%d slots=%v cursor=%s, want menu=%d slots=%v cursor=%s",
			w.window, w.slots, w.cursor, window, wantSlots, wantCursor)
	}

	if stale {
		wantState := (current + 1) & 32767
		if len(w.fullStates) != 1 || w.fullStates[0] != wantState || w.state != wantState ||
			len(w.slotUpdates) != 0 || len(w.cursorUpdates) != 0 {
			t.Errorf("stale collect packets=%v, want one complete current-window snapshot at state %d", w.events, wantState)
		}
		return
	}

	wantChanges := [...]int16{1, 11, 25}
	if len(w.fullStates) != 0 || len(w.slotUpdates) != len(wantChanges) ||
		len(w.cursorUpdates) != 1 || w.cursorUpdates[0] != wantCursor {
		t.Fatalf("fresh collect packets=%v, want three deltas and cursor %s", w.events, wantCursor)
	}
	var batch, perSlot = true, true
	for i, changed := range w.slotUpdates {
		if changed.slot != wantChanges[i] || changed.stack != "-" {
			t.Errorf("fresh slot receipt %+v, want cleared slot %d", changed, wantChanges[i])
		}
		batch = batch && changed.state == (current+1)&32767
		perSlot = perSlot && changed.state == (current+int32(i)+1)&32767
	}
	if !batch && !perSlot {
		t.Errorf("fresh deltas=%v, want the next state or successive states after %d", w.events, current)
	}
}

func sendStaleCollectClick(t *testing.T, c *conformance.PlayClient, window, state int32, slot int16, mode int32) {
	t.Helper()
	var click protocol.Buffer
	click.VarInt(window)
	click.VarInt(state)
	click.Short(slot)
	click.Byte(0)
	click.VarInt(mode)
	click.VarInt(0)   // No predicted changed slots.
	click.Bool(false) // Optional predicted cursor absent. No hashes supplied.
	if err := c.SendPacket(server.IDPlayClickContainerSB, click.Bytes()); err != nil {
		t.Fatal(err)
	}
}

type staleCollectSlot struct {
	slot  int16
	state int32
	stack string
}

type staleCollectWire struct {
	t                        *testing.T
	window, menu, state, ack int32
	slots                    [staleCollectMenuSize]string
	cursor                   string
	fullStates               []int32
	slotUpdates              []staleCollectSlot
	cursorUpdates            []string
	events                   []string
}

func (w *staleCollectWire) read(p conformance.Packet) {
	w.t.Helper()
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlayBlockChangedAck:
		seq, err := r.VarInt()
		if err != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid use ACK: %x", p.Data)
		}
		w.ack = seq
	case server.IDPlayOpenScreen:
		window, a := r.VarInt()
		menu, b := r.VarInt()
		_, c := nbt.ReadUnnamed(pktReader{r})
		if a != nil || b != nil || c != nil || r.Remaining() != 0 || window <= 0 || w.window != 0 {
			w.t.Fatalf("invalid or unexpected second screen: %x", p.Data)
		}
		w.window, w.menu = window, menu
	case server.IDPlayContainerContent, server.IDPlayContainerSlot:
		window, err := r.VarInt()
		if err != nil {
			w.t.Fatalf("missing window in packet %#x: %x", p.ID, p.Data)
		}
		if window == 0 {
			return
		}
		state, err := r.VarInt()
		if err != nil || window != w.window || state < 0 {
			w.t.Fatalf("wrong window or state in packet %#x: %x", p.ID, p.Data)
		}
		w.state = state
		if p.ID == server.IDPlayContainerContent {
			count, err := r.VarInt()
			if err != nil || count != staleCollectMenuSize {
				w.t.Fatalf("wrong chest content size %d: %v", count, err)
			}
			for i := range w.slots {
				w.slots[i] = w.stack(r)
			}
			w.cursor = w.stack(r)
			w.fullStates = append(w.fullStates, state)
			w.events = append(w.events, fmt.Sprintf("full(state=%d slots=%d sticks=%s/%s/%s seed=%s cursor=%s)",
				state, count, w.slots[1], w.slots[11], w.slots[25], w.slots[54], w.cursor))
		} else {
			slot, err := r.Short()
			if err != nil || slot < 0 || slot >= staleCollectMenuSize {
				w.t.Fatalf("invalid chest slot %d: %v", slot, err)
			}
			w.slots[slot] = w.stack(r)
			w.slotUpdates = append(w.slotUpdates, staleCollectSlot{slot, state, w.slots[slot]})
			w.events = append(w.events, fmt.Sprintf("slot(state=%d slot=%d item=%s)", state, slot, w.slots[slot]))
		}
		if r.Remaining() != 0 {
			w.t.Fatalf("trailing data in chest packet %#x: %x", p.ID, p.Data)
		}
	case server.IDPlaySetCarriedItem:
		w.cursor = w.stack(r)
		if r.Remaining() != 0 {
			w.t.Fatalf("trailing cursor data: %x", p.Data)
		}
		w.cursorUpdates = append(w.cursorUpdates, w.cursor)
		w.events = append(w.events, fmt.Sprintf("cursor(%s)", w.cursor))
	case server.IDPlayContainerClose:
		w.t.Fatalf("server closed the active chest during observation: %x", p.Data)
	}
}

func (w *staleCollectWire) stack(r *protocol.PacketReader) string {
	w.t.Helper()
	stack, err := readSlotBB(r)
	if err != nil {
		w.t.Fatalf("invalid authoritative item stack: %v", err)
	}
	return stackKey(stack)
}

func (w *staleCollectWire) block(ctx context.Context, c *conformance.PlayClient, pos [3]int32, tx int32) map[int8]noteUseStack {
	w.t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.Position(pos[0], pos[1], pos[2])
	if err := c.SendPacket(server.IDPlayBlockEntityTagQuerySB, query.Bytes()); err != nil {
		w.t.Fatal(err)
	}
	packet := waitNoteUsePacket(w.t, ctx, c, fmt.Sprintf("live chest tag %d", tx), func(p conformance.Packet) bool {
		w.read(p)
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	transaction, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	block, ok := value.(map[string]any)
	items, listOK := block["Items"].(nbt.List)
	if a != nil || b != nil || !ok || !listOK || items.Elem != nbt.TagCompound || transaction != tx || r.Len() != 0 {
		w.t.Fatalf("invalid typed chest query %d: received transaction=%d tag=%#v remaining=%d errors=%v/%v", tx, transaction, value, r.Len(), a, b)
	}
	out := map[int8]noteUseStack{}
	for _, raw := range items.Items {
		item, entryOK := raw.(map[string]any)
		slot, slotOK := item["Slot"].(int8)
		name, nameOK := item["id"].(string)
		count, countOK := item["count"].(int32)
		_, duplicate := out[slot]
		if !entryOK || !slotOK || !nameOK || !countOK || slot < 0 || slot >= 27 || count <= 0 || duplicate {
			w.t.Fatalf("invalid typed chest stack: %#v", raw)
		}
		out[slot] = noteUseStack{name, count}
	}
	return out
}
