//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestWindowZeroRecipePlacementParity checks recipe-book placement and
// result previews in the player's own 2x2 inventory grid.
func TestWindowZeroRecipePlacementParity(t *testing.T) {
	const name = "RecipeWireGrid"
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
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			p := newWindowZeroRecipeProbe(t, ctx, endpoint.addr, name)
			defer p.actor.Close()
			p.seed()
			if !p.full || p.slots[36] != windowZeroRecipeOak(20) {
				// A stale empty-slot click requests live menu contents without
				// moving the independently verified stock in hotbar.0.
				p.full = false
				p.requestContents()
				waitNoteUsePacket(t, ctx, p.actor, "window-zero full state", func(packet conformance.Packet) bool {
					p.observe(packet)
					return p.full
				})
			}
			p.fence("window0-ready")
			p.checkEmptyGrid()

			button := server.ItemStack{ID: 779, Count: 1}
			plate := server.ItemStack{ID: 795, Count: 1}
			table := server.ItemStack{ID: 360, Count: 1}
			fresh := []server.ItemStack{{}, {}, {}, {}, button, plate, {}, table}
			refill := []server.ItemStack{{}, plate, button, {}, button, plate, {}, table}
			p.place("fresh-normal", false, 606, 1, fresh)
			p.place("repeat-normal", false, 607, 2, refill)
			p.place("make-all", true, 608, 5, refill)
			p.place("capped-normal", false, 609, 5, nil)
		})
	}
}

type windowZeroRecipeSlotUpdate struct {
	revision int32
	slot     int16
	stack    server.ItemStack
}

type windowZeroRecipeProbe struct {
	t           *testing.T
	ctx         context.Context
	actor       *conformance.PlayClient
	state       int32
	full        bool
	display     int32
	slots       [46]string
	cursor      string
	events      []string
	menuPackets []int32
	updates     []windowZeroRecipeSlotUpdate
}

func newWindowZeroRecipeProbe(t *testing.T, ctx context.Context, addr, name string) *windowZeroRecipeProbe {
	t.Helper()
	p := &windowZeroRecipeProbe{t: t, ctx: ctx, actor: compactSaveOpen(t, ctx, addr, 776, name),
		display: -1, cursor: "-"}
	for _, packet := range p.actor.InitialPackets() {
		p.observe(packet)
	}
	return p
}

func (p *windowZeroRecipeProbe) observe(packet conformance.Packet) {
	p.t.Helper()
	r := protocol.NewPacketReader(packet.Data)
	readStack := func() server.ItemStack {
		stack, err := readSlotBB(r)
		if err != nil {
			p.t.Fatalf("packet %#x invalid item %x: %v", packet.ID, packet.Data, err)
		}
		return stack
	}
	switch packet.ID {
	case server.IDPlayOpenScreen:
		p.t.Fatalf("unexpected server-open container in window-zero fixture: %x", packet.Data)
	case server.IDPlayContainerClose:
		p.menuPackets = append(p.menuPackets, packet.ID)
		window, err := r.VarInt()
		if err != nil || (window == 0 && p.full) {
			p.t.Fatalf("malformed or active menu close %x", packet.Data)
		}
	case server.IDPlayContainerContent:
		p.menuPackets = append(p.menuPackets, packet.ID)
		window, a := r.VarInt()
		state, b := r.VarInt()
		size, c := r.VarInt()
		if a != nil || b != nil || c != nil || state < 0 || state > 32767 || size != 46 {
			p.t.Fatalf("malformed full content window/state/size %d/%d/%d: %x", window, state, size, packet.Data)
		}
		var slots [46]string
		for i := range slots {
			slots[i] = stackKey(readStack())
		}
		cursor := stackKey(readStack())
		if window == 0 {
			p.slots, p.state, p.cursor, p.full = slots, state, cursor, true
		}
		p.events = append(p.events, fmt.Sprintf("contents window=%d revision=%d slots=%v cursor=%s", window, state, slots, cursor))
	case server.IDPlayContainerSlot:
		p.menuPackets = append(p.menuPackets, packet.ID)
		window, a := r.VarInt()
		state, b := r.VarInt()
		slot, c := r.Short()
		if a != nil || b != nil || c != nil || state < 0 || state > 32767 || slot < 0 || int(slot) >= len(p.slots) {
			p.t.Fatalf("invalid Window Slot header %x", packet.Data)
		}
		stack := readStack()
		if window == 0 {
			p.slots[slot], p.state = stackKey(stack), state
			p.updates = append(p.updates, windowZeroRecipeSlotUpdate{state, slot, stack})
		}
		p.events = append(p.events, fmt.Sprintf("slot window=%d revision=%d slot=%d stack=%s", window, state, slot, stackKey(stack)))
	case server.IDPlaySetCarriedItem:
		p.menuPackets = append(p.menuPackets, packet.ID)
		p.cursor = stackKey(readStack())
		p.events = append(p.events, "cursor "+p.cursor)
	case server.IDPlaySetPlayerInventory:
		p.menuPackets = append(p.menuPackets, packet.ID)
		index, err := r.VarInt()
		if err != nil || index < 0 {
			p.t.Fatalf("invalid direct inventory index %x", packet.Data)
		}
		stack := stackKey(readStack())
		// The direct packet addresses the same physical storage without
		// carrying the active menu's state. Keep its identity in the trace.
		if index < 36 {
			slot := index
			if index < 9 {
				slot += 36
			}
			p.slots[slot] = stack
		}
		p.events = append(p.events, fmt.Sprintf("inventory index=%d stack=%s", index, stack))
	case 0x3f: // Place Ghost Recipe, protocol 776.
		p.menuPackets = append(p.menuPackets, packet.ID)
		p.events = append(p.events, fmt.Sprintf("ghost %x", packet.Data))
		return
	default:
		return
	}
	if r.Remaining() != 0 {
		p.t.Fatalf("trailing packet %#x bytes: %x", packet.ID, packet.Data)
	}
}

func (p *windowZeroRecipeProbe) send(id int32, body []byte) {
	p.t.Helper()
	if err := p.actor.SendPacket(id, body); err != nil {
		p.t.Fatal(err)
	}
}

func (p *windowZeroRecipeProbe) fence(marker string) {
	p.t.Helper()
	noteUseFence(p.t, p.ctx, p.actor, "recipe-wire-"+marker, p.observe)
}

func (p *windowZeroRecipeProbe) command(command string) {
	p.t.Helper()
	if err := p.actor.Command(command); err != nil {
		p.t.Fatal(err)
	}
}

func (p *windowZeroRecipeProbe) seed() {
	p.t.Helper()
	p.command("recipe take @s minecraft:crafting_table")
	p.fence("recipe-taken")
	p.command("recipe give @s minecraft:crafting_table")
	var replies []conformance.Packet
	noteUseFence(p.t, p.ctx, p.actor, "recipe-wire-display", func(packet conformance.Packet) {
		p.observe(packet)
		if packet.ID == server.IDPlaySystemChatCB {
			replies = append(replies, packet)
		}
		if packet.ID == server.IDPlayRecipeBookAdd {
			r := protocol.NewPacketReader(packet.Data)
			count, a := r.VarInt()
			display, b := r.VarInt()
			if a != nil || b != nil || count != 1 || display != 318 || p.display >= 0 || r.Remaining() == 0 {
				p.t.Fatalf("unexpected recipe Add %x", packet.Data)
			}
			p.display = display
		}
	})
	movingBorderReply(p.t, replies, "commands.recipe.give.success.single")
	if p.display != 318 {
		p.t.Fatal("missing admitted Crafting Table recipe display")
	}
	p.command("item replace entity @s hotbar.0 with minecraft:oak_planks 20")
	replies = nil
	noteUseFence(p.t, p.ctx, p.actor, "recipe-wire-stock", func(packet conformance.Packet) {
		p.observe(packet)
		if packet.ID == server.IDPlaySystemChatCB {
			replies = append(replies, packet)
		}
	})
	movingBorderReply(p.t, replies, "commands.item.entity.set.success.single")
	if stock := p.inventory(600); stock != ([36]int32{20}) {
		p.t.Fatalf("seeded stock = %v, want 20 oak in hotbar.0", stock)
	}
}

func (p *windowZeroRecipeProbe) inventory(transaction int32) [36]int32 {
	p.t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	query.VarInt(p.actor.EntityID)
	p.send(server.IDPlayEntityTagQuerySB, query.Bytes())
	packet := waitNoteUsePacket(p.t, p.ctx, p.actor, "typed player inventory", func(packet conformance.Packet) bool {
		p.observe(packet)
		return packet.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	id, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	root, ok := value.(map[string]any)
	if a != nil || b != nil || !ok || r.Len() != 0 || id != transaction || root["SelectedItemSlot"] != int32(0) {
		p.t.Fatalf("invalid owner query %x, expected transaction %d and hotbar.0", packet.Data, transaction)
	}
	p.events = append(p.events, fmt.Sprintf("owner-tag transaction=%d", transaction))
	var slots [36]int32
	if root["Inventory"] == nil {
		return slots
	}
	list, ok := root["Inventory"].(nbt.List)
	if !ok || len(list.Items) != 0 && list.Elem != nbt.TagCompound {
		p.t.Fatalf("unexpected typed inventory %#v", root["Inventory"])
	}
	for _, entry := range list.Items {
		stack, ok := entry.(map[string]any)
		slot, slotOK := stack["Slot"].(int8)
		count, countOK := stack["count"].(int32)
		if stack["count"] == nil {
			count, countOK = 1, true
		}
		if !ok || !slotOK || slot < 0 || int(slot) >= len(slots) || slots[slot] != 0 ||
			!countOK || count < 1 || count > 20 || stack["id"] != "minecraft:oak_planks" {
			p.t.Fatalf("invalid typed stock %#v", entry)
		}
		slots[slot] = count
	}
	return slots
}

func (p *windowZeroRecipeProbe) requestContents() {
	p.t.Helper()
	var click protocol.Buffer
	click.VarInt(0)
	click.VarInt((p.state + 999) & 32767)
	click.Short(9)
	click.Byte(0)
	click.VarInt(0)
	click.VarInt(0)
	click.Bool(false)
	p.send(server.IDPlayClickContainerSB, click.Bytes())
}

func (p *windowZeroRecipeProbe) place(label string, all bool, transaction, count int32, previews []server.ItemStack) {
	p.t.Helper()
	p.fence(label + "-before")
	state := p.state
	p.events, p.menuPackets, p.updates = nil, nil, nil
	var place protocol.Buffer
	place.VarInt(0)
	place.VarInt(p.display)
	place.Bool(all)
	p.send(server.IDPlayPlaceRecipeSB, place.Bytes())
	from, to := waitNotePlaybackTicks(p.t, p.ctx, p.actor, 4, p.observe)
	inventory := p.inventory(transaction)
	p.fence(label + "-after")
	p.t.Logf("%s revision=%d->%d world=%d->%d owner oak=%v receipts=%v",
		label, state, p.state, from, to, inventory, p.events)

	var want []windowZeroRecipeSlotUpdate
	next := func(slot int16, stack server.ItemStack) {
		revision := (state + int32(len(want)) + 1) & 32767
		want = append(want, windowZeroRecipeSlotUpdate{revision, slot, stack})
	}
	for _, preview := range previews {
		next(0, preview)
	}
	if len(previews) > 0 {
		oak := server.ItemStack{ID: 63, Count: count}
		for slot := int16(1); slot <= 4; slot++ {
			next(slot, oak)
		}
		if oak.Count = 20 - 4*count; oak.Count == 0 {
			oak = server.ItemStack{}
		}
		next(36, oak)
	}
	if len(p.menuPackets) != len(want) || !slices.Equal(p.updates, want) {
		p.t.Errorf("%s active menu packets=%x typed slot updates=%v, want %d ordered slot updates %v",
			label, p.menuPackets, p.updates, len(want), want)
	}
	if wantState := (state + int32(len(want))) & 32767; p.state != wantState {
		p.t.Errorf("%s active revision=%d, want %d", label, p.state, wantState)
	}

	oak := windowZeroRecipeOak(count)
	grid := [4]string(p.slots[1:5])
	if grid != ([4]string{oak, oak, oak, oak}) || p.slots[0] != windowZeroRecipeResult() || p.cursor != "-" {
		p.t.Errorf("%s grid=%v result=%s cursor=%s, want four stacks of %s, one crafting table and empty cursor",
			label, grid, p.slots[0], p.cursor, oak)
	}
	if inventory != ([36]int32{20 - 4*count}) {
		p.t.Errorf("%s owner stock=%v, want %d oak in hotbar.0", label, inventory, 20-4*count)
	}
	for i, count := range inventory {
		slot := i
		if i < 9 {
			slot = i + 36
		}
		if p.slots[slot] != windowZeroRecipeOak(count) {
			p.t.Errorf("%s menu slot %d has %s, owner slot %d has %d oak planks", label, slot, p.slots[slot], i, count)
		}
	}
}

func (p *windowZeroRecipeProbe) checkEmptyGrid() {
	p.t.Helper()
	if !p.full || p.cursor != "-" || p.slots[36] != windowZeroRecipeOak(20) {
		p.t.Fatalf("initial menu window=0 state=%d slots=%v cursor=%s", p.state, p.slots, p.cursor)
	}
	for i := 0; i <= 4; i++ {
		if p.slots[i] != "-" {
			p.t.Fatalf("unexpected initial grid item in slot %d: %q", i, p.slots[i])
		}
	}
}

func windowZeroRecipeOak(count int32) string {
	return stackKey(server.ItemStack{ID: world.ItemIDs["oak_planks"], Count: count})
}

func windowZeroRecipeResult() string {
	return stackKey(server.ItemStack{ID: world.ItemIDs["crafting_table"], Count: 1})
}
