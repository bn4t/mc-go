//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type tradeCell struct {
	slot  int
	count int32
	kind  string
}

type tradeSelection struct {
	offer   int32
	changes []tradeCell
}

type tradePlan struct {
	name, recipes             string
	items                     []string
	steps                     []tradeSelection
	returns, slots, inventory []tradeCell
	offhand                   tradeCell
}

// Protocol 776 fixtures after the stack count. In addition to the item
// holder these include the entire component patch, including the name
// and data on a marked payment and the named result.
var tradeCellBody = map[string]string{
	"stone": "010000", "other": "9f070100060800054f74686572",
	"wheat":         "d4070000",
	"cobblestone":   "3e0000",
	"emerald":       "9f070000",
	"paper":         "a1080000",
	"book":          "a2080000",
	"first":         "d4070100060800054669727374",
	"wanted":        "d40701000608000657616e746564",
	"bun":           "d50701000608000342756e",
	"marked":        "d40702000608000657616e746564000a030001780000000100",
	"berry":         "a1080100000a03000562657272790000000300",
	"voucher":       "a108010006080007566f7563686572",
	"ender_pearl":   "f8080000",
	"diamond_sword": "c4070000",
}

func (c tradeCell) body(t *testing.T) []byte {
	t.Helper()
	if c.count == 0 {
		return []byte{0}
	}
	tail, err := hex.DecodeString(tradeCellBody[c.kind])
	if err != nil || len(tail) == 0 {
		t.Fatalf("unknown trade fixture %q", c.kind)
	}
	var b protocol.Buffer
	b.VarInt(c.count)
	b.Raw(tail)
	return b.Bytes()
}

func (c tradeCell) saved() map[string]any {
	id := c.kind
	comps := map[string]any{}
	switch c.kind {
	case "other":
		id = "emerald"
		comps["minecraft:custom_name"] = "Other"
	case "first", "wanted", "marked":
		id = "wheat"
		name := "Wanted"
		if c.kind == "first" {
			name = "First"
		}
		comps["minecraft:custom_name"] = name
		if c.kind == "marked" {
			comps["minecraft:custom_data"] = map[string]any{"x": int32(1)}
		}
	case "berry", "mixed":
		id = "paper"
		data := map[string]any{"berry": int32(3)}
		if c.kind == "mixed" {
			data["m"] = int32(2)
		}
		comps["minecraft:custom_data"] = data
	}
	tag := map[string]any{"Slot": int8(c.slot), "count": c.count, "id": "minecraft:" + id}
	if len(comps) != 0 {
		tag["components"] = comps
	}
	return tag
}

func (tc tradePlan) checkOwner(p *entityReachProbe) {
	t := p.t
	t.Helper()
	d := p.query(p.client.EntityID, nil)
	list, ok := d["Inventory"].(nbt.List)
	if !ok || len(list.Items) != len(tc.inventory) {
		t.Fatalf("%s inventory %#v, want %+v", tc.name, d["Inventory"], tc.inventory)
	}
	for i, c := range tc.inventory {
		if !reflect.DeepEqual(list.Items[i], c.saved()) {
			t.Fatalf("%s entry %d %#v, want %#v", tc.name, i, list.Items[i], c.saved())
		}
	}
	equipment, _ := d["equipment"].(map[string]any)
	stack, _ := equipment["offhand"].(map[string]any)
	if tc.offhand.count > 0 {
		if stack["id"] != "minecraft:"+tc.offhand.kind || stack["count"] != tc.offhand.count {
			t.Fatalf("%s offhand %#v, want %v", tc.name, stack, tc.offhand)
		}
	} else if len(stack) != 0 {
		t.Fatalf("%s unexpected offhand %#v", tc.name, stack)
	}
}

// Setup starts from the login snapshot. Clear broadcasts every occupied
// slot and the player result, then each distinct placement has one update.
type tradeInventory struct {
	state    int32
	occupied int
}

func (inv *tradeInventory) prepare(p *entityReachProbe, items []string) {
	p.command("clear @s")
	for _, item := range items {
		p.command("item replace entity @s " + item)
	}
	inv.state += int32(inv.occupied + 1 + len(items))
}
func (inv *tradeInventory) verifyClose(p *entityReachProbe, tc tradePlan, got []conformance.Packet) {
	p.t.Helper()
	verifyTradePackets(p.t, tc.name+" close", got, 0, &inv.state, tc.returns, tc.slots)
	tc.checkOwner(p)
	inv.occupied = len(tc.inventory)
	if tc.offhand.count > 0 {
		inv.occupied++
	}
}

func merchantPackets(p *entityReachProbe, action func(), observers ...func(conformance.Packet)) []conformance.Packet {
	var got []conformance.Packet
	action()
	waitInventoryFrames(p, func(pkt conformance.Packet) {
		for _, observe := range observers {
			observe(pkt)
		}
		switch pkt.ID {
		case server.IDPlayOpenScreen, server.IDPlayContainerContent, server.IDPlayContainerSlot,
			server.IDPlayContainerClose, server.IDPlayMerchantOffers, server.IDPlaySetPlayerInventory,
			server.IDPlaySetCursorItem, server.IDPlayContainerProperty:
			got = append(got, pkt)
		}
	})
	return got
}

func verifyTradePackets(t *testing.T, stage string, got []conformance.Packet, window int32, state *int32, returns, slots []tradeCell) {
	t.Helper()
	if len(got) != len(returns)+len(slots) {
		t.Fatalf("%s received %d packets %+v, want %d returns and %d slots", stage, len(got), got, len(returns), len(slots))
	}
	for i, c := range returns {
		var b protocol.Buffer
		b.VarInt(int32(c.slot))
		b.Raw(c.body(t))
		if got[i].ID != server.IDPlaySetPlayerInventory || !bytes.Equal(b.Bytes(), got[i].Data) {
			t.Fatalf("%s return %d %#x %x, want set_player_inventory %x", stage, i, got[i].ID, got[i].Data, b.Bytes())
		}
	}
	for i, c := range slots {
		pkt := got[i+len(returns)]
		r := protocol.NewPacketReader(pkt.Data)
		w, a := r.VarInt()
		revision, b := r.VarInt()
		slot, d := r.Short()
		tail, e := r.Read(r.Remaining())
		if pkt.ID != server.IDPlayContainerSlot || a != nil || b != nil || d != nil || e != nil || w != window || int(slot) != c.slot || revision < 0 || revision > 32767 || !bytes.Equal(tail, c.body(t)) {
			t.Fatalf("%s slot %d packet %#x %x, want window %d slot %d stack %x", stage, i, pkt.ID, pkt.Data, window, c.slot, c.body(t))
		}
		if revision != (*state+1)&32767 {
			t.Fatalf("%s revision %d after %d", stage, revision, *state)
		}
		*state = revision
	}
}

func TestMerchantSelectionParity(t *testing.T) {
	testMerchantSelections(t, "TradeMoves", tradeSelections(), false)
}

// Once an offer screen is open the player may still move payments by
// selecting an offer after a switch to spectator. Attempting to buy
// must only refresh the current menu, including every payment and item.
func TestMerchantSelectionSpectatorParity(t *testing.T) {
	testMerchantSelections(t, "TradeView", []tradePlan{switchingTradePlan()}, true)
}

func checkSpectatorOfferBB(p *entityReachProbe, win int32, state *int32) {
	t := p.t
	t.Helper()
	for _, hint := range []int32{2147483647, -2147483648} {
		reply := merchantPackets(p, func() {
			var b protocol.Buffer
			b.VarInt(hint)
			sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, b.Bytes())
		})
		verifyTradePackets(t, fmt.Sprintf("hint %d", hint), reply, win, state, nil, nil)
	}
	reply := merchantPackets(p, func() { sendStaleCollectClick(t, p.client, win, *state, 2, 0) })
	// After the first selection the combined 64 wheat are in slot 0.
	// The second cost is empty and slot 2 holds the emerald preview.
	var slots [39]tradeCell
	for _, cell := range []tradeCell{{0, 64, "wheat"}, {2, 3, "emerald"}, {4, 4, "emerald"}, {30, 8, "wheat"}, {33, 21, "paper"}} {
		slots[cell.slot] = cell
	}
	*state = (*state + 1) & 32767
	var want protocol.Buffer
	want.VarInt(win)
	want.VarInt(*state)
	want.VarInt(int32(len(slots)))
	for _, cell := range slots {
		want.Raw(cell.body(t))
	}
	want.VarInt(0)
	if len(reply) != 1 || reply[0].ID != server.IDPlayContainerContent || !bytes.Equal(reply[0].Data, want.Bytes()) {
		t.Fatalf("spectator click got %v want one refresh %x", reply, want.Bytes())
	}
}

func testMerchantSelections(t *testing.T, name string, cases []tradePlan, spectator bool) {
	t.Helper()
	runMobAirProbe(t, name, func(p *mobAirProbe) {
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		enableInventoryClock(p.entityReachProbe)
		owner := tradeInventory{state: 1}
		for index, tc := range cases {
			t.Log(tc.name)
			owner.prepare(p.entityReachProbe, tc.items)
			tag := fmt.Sprintf("trade_move%d", index)
			cmd := fmt.Sprintf(`summon villager 10.5 -60 .5 {Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b,Offers:{Recipes:[%s]}}`, tag, tc.recipes)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, "villager", 10.5, -60, .5)
			p.query(id, nil)
			opening := merchantPackets(p.entityReachProbe, func() { interactEquine(t, p.client, id) })
			if len(opening) != 3 || opening[0].ID != server.IDPlayOpenScreen || opening[1].ID != server.IDPlayContainerContent || opening[2].ID != server.IDPlayMerchantOffers {
				t.Fatalf("%s opening %+v", tc.name, opening)
			}
			r := protocol.NewPacketReader(opening[1].Data)
			win, a := r.VarInt()
			state, b := r.VarInt()
			size, d := r.VarInt()
			if a != nil || b != nil || d != nil || win != int32(index+1) || state != 1 || size != 39 {
				t.Fatalf("initial menu %x", opening[1].Data)
			}
			if spectator {
				p.command("gamemode spectator")
			}
			for i, step := range tc.steps {
				got := merchantPackets(p.entityReachProbe, func() {
					var choice protocol.Buffer
					if spectator && i == 0 {
						// A nonminimal VarInt for the first offer, zero.
						choice.Raw([]byte{0x80, 0x80, 0x80, 0x80, 0})
					} else {
						choice.VarInt(step.offer)
					}
					sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, choice.Bytes())
				})
				verifyTradePackets(t, fmt.Sprintf("%s step %d offer %d", tc.name, i, step.offer), got, win, &state, nil, step.changes)
				if spectator && i == 0 {
					checkSpectatorOfferBB(p.entityReachProbe, win, &state)
				}
			}
			closePackets := merchantPackets(p.entityReachProbe, func() {
				var close protocol.Buffer
				close.VarInt(win)
				sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, close.Bytes())
			})
			owner.verifyClose(p.entityReachProbe, tc, closePackets)
			if spectator {
				stale := merchantPackets(p.entityReachProbe, func() { sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, []byte{0}) })
				if len(stale) != 0 {
					t.Fatalf("closed menu selection got %v", stale)
				}
			}
			p.command("tp @e[tag=" + tag + ",limit=1] 30.5 -60 20.5")
		}
	})
}

func switchingTradePlan() tradePlan {
	examples := merchantExamples()
	return tradePlan{
		name:    "repeat and switch two payments",
		offhand: tradeCell{kind: "wheat", count: 7},
		recipes: examples["wheat"].source + "," + examples["paper"].source + "," + examples["sold"].source,
		items:   []string{`weapon.mainhand with wheat 8`, `weapon.offhand with wheat 7`, `inventory.0 with wheat 3`, `inventory.1 with emerald 4`, `hotbar.3 with paper 21`, `inventory.9 with wheat 61`},
		steps: []tradeSelection{{0, []tradeCell{{0, 64, "wheat"}, {2, 3, "emerald"}, {slot: 3}, {slot: 12}}},
			{0, []tradeCell{{slot: 30}, {38, 8, "wheat"}}},
			{1, []tradeCell{{0, 21, "paper"}, {1, 4, "emerald"}, {2, 2, "book"}, {slot: 4}, {slot: 33}, {37, 8, "wheat"}, {38, 64, "wheat"}}},
			{2, []tradeCell{{0, 4, "emerald"}, {slot: 1}, {slot: 2}, {36, 21, "paper"}}},
			{3, nil},
			{0, []tradeCell{{0, 64, "wheat"}, {2, 3, "emerald"}, {35, 4, "emerald"}, {slot: 37}, {38, 8, "wheat"}}},
			{127, nil},
			{-1, nil},
			{1, []tradeCell{{0, 21, "paper"}, {1, 4, "emerald"}, {2, 2, "book"}, {slot: 35}, {slot: 36}, {37, 8, "wheat"}, {38, 64, "wheat"}}}},
		returns: []tradeCell{{0, 21, "paper"}, {1, 4, "emerald"}}, slots: []tradeCell{{36, 21, "paper"}, {37, 4, "emerald"}},
		inventory: []tradeCell{{0, 21, "paper"}, {1, 4, "emerald"}, {7, 8, "wheat"}, {8, 64, "wheat"}},
	}
}

func tradeSelections() []tradePlan {
	examples := merchantExamples()
	return []tradePlan{
		switchingTradePlan(),
		{
			name:    "offhand excluded",
			offhand: tradeCell{kind: "wheat", count: 7},
			recipes: examples["wheat"].source,
			items:   []string{`weapon.offhand with wheat 7`},
			steps:   []tradeSelection{{0, nil}},
			returns: nil, slots: nil,
			inventory: nil,
		},
		{
			name:    "short payment",
			recipes: examples["wheat"].source,
			items:   []string{`inventory.0 with wheat 1`},
			steps: []tradeSelection{{0, []tradeCell{{0, 1, "wheat"}, {slot: 3}}},
				{0, nil}},
			returns: []tradeCell{{0, 1, "wheat"}}, slots: []tradeCell{{36, 1, "wheat"}},
			inventory: []tradeCell{{0, 1, "wheat"}},
		},
		{
			name:    "different names",
			recipes: examples["wheat"].source,
			items:   []string{`inventory.0 with wheat[custom_name="First"] 2`, `inventory.1 with wheat 9`, `inventory.2 with wheat[custom_name="First"] 3`},
			steps: []tradeSelection{{0, []tradeCell{{0, 5, "first"}, {2, 3, "emerald"}, {slot: 3}, {slot: 5}}},
				{0, []tradeCell{{0, 9, "wheat"}, {slot: 4}, {38, 5, "first"}}}},
			returns: []tradeCell{{0, 9, "wheat"}}, slots: []tradeCell{{36, 9, "wheat"}},
			inventory: []tradeCell{{0, 9, "wheat"}, {8, 5, "first"}},
		},
		{
			name:    "repeated component filter",
			recipes: examples["named"].source,
			items:   []string{`inventory.0 with wheat 10`, `inventory.1 with wheat[custom_name="Wanted"] 3`, `inventory.2 with wheat[custom_name="Wanted",custom_data={x:1}] 5`},
			steps: []tradeSelection{{0, []tradeCell{{0, 3, "wanted"}, {2, 2, "bun"}, {slot: 4}}},
				{0, []tradeCell{{0, 5, "marked"}, {slot: 5}, {38, 3, "wanted"}}}},
			returns: []tradeCell{{0, 5, "marked"}}, slots: []tradeCell{{36, 5, "marked"}},
			inventory: []tradeCell{{0, 5, "marked"}, {8, 3, "wanted"}, {9, 10, "wheat"}},
		},
		{
			name:    "extra component accepted",
			recipes: examples["named"].source,
			items:   []string{`inventory.0 with wheat 10`, `inventory.1 with wheat[custom_name="Wanted",custom_data={x:1}] 5`},
			steps: []tradeSelection{{0, []tradeCell{{0, 5, "marked"}, {2, 2, "bun"}, {slot: 4}}},
				{0, nil}},
			returns: []tradeCell{{0, 5, "marked"}}, slots: []tradeCell{{36, 5, "marked"}},
			inventory: []tradeCell{{0, 5, "marked"}, {9, 10, "wheat"}},
		},
		{
			name:    "custom data exact match",
			recipes: examples["data"].source,
			items:   []string{`inventory.0 with paper[custom_data={berry:3,m:2}] 3`, `inventory.1 with paper[custom_data={berry:3}] 4`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 4, "berry"}, {2, 1, "voucher"}, {slot: 4}}}},
			returns: []tradeCell{{0, 4, "berry"}}, slots: []tradeCell{{36, 4, "berry"}},
			inventory: []tradeCell{{0, 4, "berry"}, {9, 3, "mixed"}},
		},
		{
			name:    "one short of adjusted price",
			recipes: examples["paper"].source,
			items:   []string{`inventory.1 with paper 10`, `inventory.0 with emerald 1`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 10, "paper"}, {1, 1, "emerald"}, {slot: 3}, {slot: 4}}}},
			returns: []tradeCell{{0, 10, "paper"}, {1, 1, "emerald"}}, slots: []tradeCell{{36, 10, "paper"}, {37, 1, "emerald"}},
			inventory: []tradeCell{{0, 10, "paper"}, {1, 1, "emerald"}},
		},
		{
			name:    "at adjusted price",
			recipes: examples["paper"].source,
			items:   []string{`inventory.1 with paper 11`, `inventory.0 with emerald 1`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 11, "paper"}, {1, 1, "emerald"}, {2, 2, "book"}, {slot: 3}, {slot: 4}}}},
			returns: []tradeCell{{0, 11, "paper"}, {1, 1, "emerald"}}, slots: []tradeCell{{36, 11, "paper"}, {37, 1, "emerald"}},
			inventory: []tradeCell{{0, 11, "paper"}, {1, 1, "emerald"}},
		},
		{
			name:    "second payment alone",
			recipes: examples["paper"].source,
			items:   []string{`inventory.0 with emerald 1`},
			steps:   []tradeSelection{{0, []tradeCell{{1, 1, "emerald"}, {slot: 3}}}},
			returns: []tradeCell{{0, 1, "emerald"}}, slots: []tradeCell{{36, 1, "emerald"}},
			inventory: []tradeCell{{0, 1, "emerald"}},
		},
		{
			name:    "two eligible results",
			recipes: examples["wheat"].source + "," + `{buy:{id:"minecraft:wheat",count:3},sell:{id:"minecraft:paper",count:3}}`,
			items:   []string{`inventory.1 with wheat 3`},
			steps: []tradeSelection{{1, []tradeCell{{0, 3, "wheat"}, {2, 3, "paper"}, {slot: 4}}},
				{0, []tradeCell{{2, 3, "emerald"}}},
				{1, []tradeCell{{2, 3, "paper"}}},
				{1, nil}},
			returns: []tradeCell{{0, 3, "wheat"}}, slots: []tradeCell{{36, 3, "wheat"}},
			inventory: []tradeCell{{0, 3, "wheat"}},
		},
		{
			name:    "positive hint requires matching offer",
			recipes: examples["wheat"].source + "," + `{buy:{id:"minecraft:wheat",count:3},sell:{id:"minecraft:paper",count:3}}`,
			items:   []string{`inventory.1 with wheat 2`},
			steps: []tradeSelection{{1, []tradeCell{{0, 2, "wheat"}, {slot: 4}}},
				{0, []tradeCell{{2, 3, "emerald"}}}},
			returns: []tradeCell{{0, 2, "wheat"}}, slots: []tradeCell{{36, 2, "wheat"}},
			inventory: []tradeCell{{0, 2, "wheat"}},
		},
		{
			name:    "cap at stack size",
			recipes: `{buy:{id:"minecraft:wheat",count:95},sell:{id:"minecraft:emerald",count:3}}`,
			items:   []string{`inventory.0 with wheat 64`, `inventory.1 with wheat 3`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 64, "wheat"}, {2, 3, "emerald"}, {slot: 3}}}},
			returns: []tradeCell{{10, 64, "wheat"}, {0, 3, "wheat"}}, slots: []tradeCell{{10, 64, "wheat"}, {36, 3, "wheat"}},
			inventory: []tradeCell{{0, 3, "wheat"}, {10, 64, "wheat"}},
		},
		{
			name:    "minimum price",
			recipes: `{buy:{id:"minecraft:wheat",count:95},sell:{id:"minecraft:emerald",count:3},specialPrice:-100}`,
			items:   []string{`inventory.0 with wheat 1`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 1, "wheat"}, {2, 3, "emerald"}, {slot: 3}}}},
			returns: []tradeCell{{0, 1, "wheat"}}, slots: []tradeCell{{36, 1, "wheat"}},
			inventory: []tradeCell{{0, 1, "wheat"}},
		},
		{
			name:    "fractional demand",
			recipes: `{buy:{id:"minecraft:wheat",count:3},sell:{id:"minecraft:emerald",count:3},priceMultiplier:0.5f,demand:1,specialPrice:-1}`,
			items:   []string{`inventory.0 with wheat 3`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 3, "wheat"}, {2, 3, "emerald"}, {slot: 3}}}},
			returns: []tradeCell{{0, 3, "wheat"}}, slots: []tradeCell{{36, 3, "wheat"}},
			inventory: []tradeCell{{0, 3, "wheat"}},
		},
		{
			name:    "same item consumes first stack",
			recipes: `{buy:{id:"minecraft:wheat",count:2},sell:{id:"minecraft:emerald",count:3},buyB:{id:"minecraft:wheat",count:1}}`,
			items:   []string{`inventory.0 with wheat 3`, `inventory.1 with wheat 9`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 12, "wheat"}, {slot: 3}, {slot: 4}}}},
			returns: []tradeCell{{0, 12, "wheat"}}, slots: []tradeCell{{36, 12, "wheat"}},
			inventory: []tradeCell{{0, 12, "wheat"}},
		},
		{
			name:    "same item splits at maximum",
			recipes: `{buy:{id:"minecraft:wheat",count:2},sell:{id:"minecraft:emerald",count:3},buyB:{id:"minecraft:wheat",count:1}}`,
			items:   []string{`inventory.0 with wheat 63`, `inventory.1 with wheat 9`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 64, "wheat"}, {1, 8, "wheat"}, {2, 3, "emerald"}, {slot: 3}, {slot: 4}}}},
			returns: []tradeCell{{0, 64, "wheat"}, {1, 8, "wheat"}}, slots: []tradeCell{{36, 64, "wheat"}, {37, 8, "wheat"}},
			inventory: []tradeCell{{0, 64, "wheat"}, {1, 8, "wheat"}},
		},
		{
			name:    "out of stock",
			recipes: examples["zero"].source,
			items:   []string{`inventory.0 with wheat 4`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 4, "wheat"}, {slot: 3}}}},
			returns: []tradeCell{{0, 4, "wheat"}}, slots: []tradeCell{{36, 4, "wheat"}},
			inventory: []tradeCell{{0, 4, "wheat"}},
		},
		{
			name:    "reverse hotbar merge",
			recipes: examples["wheat"].source,
			items:   []string{`inventory.0 with wheat 5`, `hotbar.8 with wheat 7`, `hotbar.7 with wheat 61`},
			steps: []tradeSelection{{0, []tradeCell{{0, 64, "wheat"}, {2, 3, "emerald"}, {slot: 3}, {37, 2, "wheat"}}},
				{0, []tradeCell{{slot: 37}, {38, 9, "wheat"}}},
				{0, nil}},
			returns: []tradeCell{{8, 64, "wheat"}, {0, 9, "wheat"}}, slots: []tradeCell{{36, 9, "wheat"}, {44, 64, "wheat"}},
			inventory: []tradeCell{{0, 9, "wheat"}, {8, 64, "wheat"}},
		},
		{
			name:    "pearl capacity",
			recipes: `{buy:{id:"minecraft:ender_pearl",count:2},sell:{id:"minecraft:emerald",count:3}}`,
			items:   []string{`inventory.1 with ender_pearl 10`, `inventory.3 with ender_pearl 12`},
			steps: []tradeSelection{{0, []tradeCell{{0, 16, "ender_pearl"}, {2, 3, "emerald"}, {slot: 4}, {6, 6, "ender_pearl"}}},
				{0, []tradeCell{{slot: 6}, {38, 6, "ender_pearl"}}}},
			returns: []tradeCell{{8, 16, "ender_pearl"}, {0, 6, "ender_pearl"}}, slots: []tradeCell{{36, 6, "ender_pearl"}, {44, 16, "ender_pearl"}},
			inventory: []tradeCell{{0, 6, "ender_pearl"}, {8, 16, "ender_pearl"}},
		},
		{
			name:    "single-item capacity",
			recipes: `{buy:{id:"minecraft:diamond_sword",count:2},sell:{id:"minecraft:emerald",count:3}}`,
			items:   []string{`inventory.2 with diamond_sword`, `hotbar.0 with diamond_sword`},
			steps:   []tradeSelection{{0, []tradeCell{{0, 1, "diamond_sword"}, {2, 3, "emerald"}, {slot: 5}}}},
			returns: []tradeCell{{1, 1, "diamond_sword"}}, slots: []tradeCell{{37, 1, "diamond_sword"}},
			inventory: []tradeCell{{0, 1, "diamond_sword"}, {1, 1, "diamond_sword"}},
		},
	}
}
