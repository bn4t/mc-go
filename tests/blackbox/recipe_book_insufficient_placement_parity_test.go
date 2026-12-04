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

func TestRecipeBookInsufficientPlacementParity(t *testing.T) {
	const tableName, gridName = "RecipeGhostTab", "RecipeGhostGrid"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(tableName, gridName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(tableName, 4)
			s.SetOpLevel(gridName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name+"/table", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			p := newRecipeGhostProbe(t, ctx, endpoint.addr, tableName, -1)
			d := movingBorderDriver{t: t, ctx: ctx, client: p.actor}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, p.actor, [3]float64{7.5, 162, 9.5})
			movingBorderReply(t, d.command("setblock 7 162 8 minecraft:crafting_table"), "commands.setblock.success")
			noteUseCondition(t, &d, "if block 7 162 8 minecraft:crafting_table if entity @s[gamemode=survival]")
			p.seed()
			const sequence = 810
			var use protocol.Buffer
			use.VarInt(0)
			use.Position(7, 162, 8)
			use.VarInt(1)
			use.Float(.5)
			use.Float(1)
			use.Float(.5)
			use.Bool(false)
			use.Bool(false)
			use.VarInt(sequence)
			p.send(server.IDPlayUseItemOnSB, use.Bytes())
			waitNoteUsePacket(t, ctx, p.actor, "actual crafting table and use ACK", func(packet conformance.Packet) bool {
				p.observe(packet)
				return p.window > 0 && p.full && p.ack == sequence
			})
			p.fence("table-open")
			p.checkEmptyGrid(9, 37)
			p.place("table-insufficient", 601, 9, 37, 1)
		})

		t.Run(endpoint.name+"/window0", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			p := newRecipeGhostProbe(t, ctx, endpoint.addr, gridName, 0)
			p.seed()
			if !p.full || p.slots[36] != recipeGhostOak(3) {
				// If setup did not publish a seeded window 0, request
				// full contents with one stale empty-slot click.
				p.full = false
				var click protocol.Buffer
				click.VarInt(0)
				click.VarInt((p.state + 999) & 32767)
				click.Short(9)
				click.Byte(0)
				click.VarInt(0)
				click.VarInt(0)
				click.Bool(false)
				p.send(server.IDPlayClickContainerSB, click.Bytes())
				waitNoteUsePacket(t, ctx, p.actor, "window-zero full state", func(packet conformance.Packet) bool {
					p.observe(packet)
					return p.full
				})
			}
			p.fence("window0-ready")
			p.checkEmptyGrid(4, 36)
			p.place("window0-insufficient", 601, 4, 36, 4)
		})
	}
}

type recipeGhostProbe struct {
	t           *testing.T
	ctx         context.Context
	actor       *conformance.PlayClient
	window      int32
	state       int32
	ack         int32
	full        bool
	display     int32
	displayBody []byte
	slots       [46]string
	cursor      string
	events      []string
}

func newRecipeGhostProbe(t *testing.T, ctx context.Context, addr, name string, window int32) *recipeGhostProbe {
	t.Helper()
	p := &recipeGhostProbe{t: t, ctx: ctx, actor: compactSaveOpen(t, ctx, addr, 776, name),
		window: window, display: -1, cursor: "-"}
	for _, packet := range p.actor.InitialPackets() {
		p.observe(packet)
	}
	return p
}

func (p *recipeGhostProbe) observe(packet conformance.Packet) {
	p.t.Helper()
	r := protocol.NewPacketReader(packet.Data)
	readStack := func() string {
		stack, err := readSlotBB(r)
		if err != nil {
			p.t.Fatalf("packet %#x invalid item %x: %v", packet.ID, packet.Data, err)
		}
		return stackKey(stack)
	}
	switch packet.ID {
	case server.IDPlayOpenScreen:
		window, a := r.VarInt()
		menu, b := r.VarInt()
		if a != nil || b != nil || window <= 0 || p.window >= 0 || menu != 12 {
			p.t.Fatalf("unexpected Open Screen %x while window=%d, menu=%d", packet.Data, p.window, menu)
		}
		p.window = window
		return
	case server.IDPlayBlockChangedAck:
		ack, err := r.VarInt()
		if err != nil {
			p.t.Fatalf("malformed use ACK %x", packet.Data)
		}
		p.ack = ack
	case server.IDPlayContainerClose:
		window, err := r.VarInt()
		if err != nil || (window == p.window && p.full) {
			p.t.Fatalf("malformed or active menu close %x", packet.Data)
		}
		p.events = append(p.events, fmt.Sprintf("close window=%d", window))
	case server.IDPlayContainerProperty:
		window, a := r.VarInt()
		property, b := r.Short()
		value, c := r.Short()
		if a != nil || b != nil || c != nil {
			p.t.Fatalf("malformed container property %x", packet.Data)
		}
		p.events = append(p.events, fmt.Sprintf("property window=%d id=%d value=%d", window, property, value))
	case server.IDPlayContainerContent:
		window, a := r.VarInt()
		state, b := r.VarInt()
		size, c := r.VarInt()
		if a != nil || b != nil || c != nil || size != 46 {
			p.t.Fatalf("malformed full content window/state/size %d/%d/%d: %x", window, state, size, packet.Data)
		}
		var slots [46]string
		for i := range slots {
			slots[i] = readStack()
		}
		cursor := readStack()
		if window == p.window {
			p.slots, p.state, p.cursor, p.full = slots, state, cursor, true
		}
		p.events = append(p.events, fmt.Sprintf("contents window=%d revision=%d slots=%v cursor=%s", window, state, slots, cursor))
	case server.IDPlayContainerSlot:
		window, a := r.VarInt()
		state, b := r.VarInt()
		slot, c := r.Short()
		if a != nil || b != nil || c != nil || slot < 0 || int(slot) >= len(p.slots) {
			p.t.Fatalf("invalid Window Slot header %x", packet.Data)
		}
		stack := readStack()
		if window == p.window {
			p.slots[slot], p.state = stack, state
		}
		p.events = append(p.events, fmt.Sprintf("slot window=%d revision=%d slot=%d stack=%s", window, state, slot, stack))
	case server.IDPlaySetCarriedItem:
		p.cursor = readStack()
		p.events = append(p.events, "cursor "+p.cursor)
	case server.IDPlaySetPlayerInventory:
		index, err := r.VarInt()
		if err != nil || index < 0 {
			p.t.Fatalf("invalid direct inventory index %x", packet.Data)
		}
		stack := readStack()
		// The direct packet addresses the same physical storage without
		// carrying the active menu's state. Keep its identity in the trace.
		if p.window >= 0 && index < 36 {
			slot := index
			if index < 9 {
				slot += 36
			}
			if p.window > 0 {
				slot++
			}
			p.slots[slot] = stack
		}
		p.events = append(p.events, fmt.Sprintf("inventory index=%d stack=%s", index, stack))
	case 0x3f: // Protocol 776 Place Ghost Recipe.
		window, err := r.VarInt()
		display, bodyErr := r.Read(r.Remaining())
		if err != nil || bodyErr != nil || window != p.window || len(display) == 0 {
			p.t.Fatalf("invalid ghost body %x for window=%d: %v/%v", packet.Data, p.window, err, bodyErr)
		}
		p.events = append(p.events, fmt.Sprintf("ghost window=%d same_as_unlock=%v display=%x body=%x",
			window, bytes.Equal(display, p.displayBody), display, packet.Data))
	default:
		return
	}
	if r.Remaining() != 0 {
		p.t.Fatalf("trailing packet %#x bytes: %x", packet.ID, packet.Data)
	}
}

func (p *recipeGhostProbe) send(id int32, body []byte) {
	p.t.Helper()
	if err := p.actor.SendPacket(id, body); err != nil {
		p.t.Fatal(err)
	}
}

func (p *recipeGhostProbe) fence(marker string) {
	p.t.Helper()
	noteUseFence(p.t, p.ctx, p.actor, "recipe-ghost-"+marker, p.observe)
}

func (p *recipeGhostProbe) command(command string) {
	p.t.Helper()
	if err := p.actor.Command(command); err != nil {
		p.t.Fatal(err)
	}
}

func (p *recipeGhostProbe) seed() {
	p.t.Helper()
	p.command("recipe take @s minecraft:crafting_table")
	p.fence("recipe-taken")
	p.command("recipe give @s minecraft:crafting_table")
	var replies []conformance.Packet
	noteUseFence(p.t, p.ctx, p.actor, "recipe-ghost-display", func(packet conformance.Packet) {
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
			want := recipeGhostCraftingTableDisplay()
			body, err := r.Read(len(want))
			if err != nil || r.Remaining() == 0 || !bytes.Equal(body, want) {
				p.t.Fatalf("targeted unlock carried unexpected Crafting Table display: %x, want %x", body, want)
			}
			p.displayBody = body
		}
	})
	movingBorderReply(p.t, replies, "commands.recipe.give.success.single")
	if p.display != 318 {
		p.t.Fatal("missing admitted Crafting Table recipe display")
	}
	p.command("item replace entity @s hotbar.0 with minecraft:oak_planks 3")
	replies = nil
	noteUseFence(p.t, p.ctx, p.actor, "recipe-ghost-stock", func(packet conformance.Packet) {
		p.observe(packet)
		if packet.ID == server.IDPlaySystemChatCB {
			replies = append(replies, packet)
		}
	})
	movingBorderReply(p.t, replies, "commands.item.entity.set.success.single")
	if stock := p.inventory(600); stock != ([36]int32{3}) {
		p.t.Fatalf("seeded stock = %v, want three oak in hotbar.0", stock)
	}
}

func (p *recipeGhostProbe) inventory(transaction int32) [36]int32 {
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

func (p *recipeGhostProbe) place(label string, transaction int32, gridSize, hotbar, previews int) {
	p.t.Helper()
	p.fence(label + "-before")
	state := p.state
	p.events = nil
	var place protocol.Buffer
	place.VarInt(p.window)
	place.VarInt(p.display)
	place.Bool(false)
	p.send(server.IDPlayPlaceRecipeSB, place.Bytes())
	from, to := waitNotePlaybackTicks(p.t, p.ctx, p.actor, 4, p.observe)
	inventory := p.inventory(transaction)
	p.fence(label + "-after")
	grid := p.slots[1 : gridSize+1]
	p.t.Logf("%s display=%d window=%d revision=%d->%d world=%d->%d grid=%v result=%s inventory_oak_by_slot=%v cursor=%s packets=%v",
		label, p.display, p.window, state, p.state, from, to, grid, p.slots[0], inventory, p.cursor, p.events)
	var wantEvents []string
	for range previews {
		state = (state + 1) & 32767
		wantEvents = append(wantEvents, fmt.Sprintf("slot window=%d revision=%d slot=0 stack=-", p.window, state))
	}
	wantEvents = append(wantEvents, p.expectedGhostEvent(), fmt.Sprintf("owner-tag transaction=%d", transaction))
	if !slices.Equal(p.events, wantEvents) || p.state != state {
		p.t.Errorf("recipe rejection revision=%d packets=%v, want revision=%d packets=%v", p.state, p.events, state, wantEvents)
	}
	if inventory != ([36]int32{3}) {
		p.t.Errorf("inventory after recipe rejection=%v, want the three original hotbar planks", inventory)
	}
	p.checkEmptyGrid(gridSize, hotbar)
}

func (p *recipeGhostProbe) expectedGhostEvent() string {
	var ghost protocol.Buffer
	ghost.VarInt(p.window)
	ghost.Raw(p.displayBody)
	return fmt.Sprintf("ghost window=%d same_as_unlock=true display=%x body=%x", p.window, p.displayBody, ghost.Bytes())
}

func recipeGhostCraftingTableDisplay() []byte {
	// Protocol 776 shaped display with four plank tag slots, the
	// Crafting Table item template and the Crafting Table station.
	var display protocol.Buffer
	display.VarInt(1)
	display.VarInt(2)
	display.VarInt(2)
	display.VarInt(4)
	for range 4 {
		display.VarInt(6)
		display.String("minecraft:planks")
	}
	display.VarInt(5)
	display.VarInt(world.ItemIDs["crafting_table"])
	display.VarInt(1)
	display.VarInt(0)
	display.VarInt(0)
	display.VarInt(4)
	display.VarInt(world.ItemIDs["crafting_table"])
	return display.Bytes()
}

func (p *recipeGhostProbe) checkEmptyGrid(gridSize, hotbar int) {
	p.t.Helper()
	if !p.full || p.cursor != "-" || p.slots[hotbar] != recipeGhostOak(3) {
		p.t.Fatalf("expected empty grid and seeded stock in menu window=%d state=%d slots=%v cursor=%s", p.window, p.state, p.slots, p.cursor)
	}
	for i := 0; i <= gridSize; i++ {
		if p.slots[i] != "-" {
			p.t.Fatalf("unexpected grid item in slot %d: %q", i, p.slots[i])
		}
	}
}

func recipeGhostOak(count int32) string {
	return stackKey(server.ItemStack{ID: world.ItemIDs["oak_planks"], Count: count})
}
