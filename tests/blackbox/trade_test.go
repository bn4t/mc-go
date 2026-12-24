//go:build blackbox

package blackbox

import (
	"bytes"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func sendTradeClick(p *entityReachProbe, win, state int32, slot int, button byte, mode int32) {
	var b protocol.Buffer
	b.VarInt(win)
	b.VarInt(state)
	b.Short(int16(slot))
	b.Byte(button)
	b.VarInt(mode)
	b.VarInt(0)
	b.Bool(false)
	sendChatWirePacket(p.t, p.client, server.IDPlayClickContainerSB, b.Bytes())
}

func checkTradeCursor(t *testing.T, got []conformance.Packet, cursor tradeCell) []conformance.Packet {
	t.Helper()
	if cursor.count == 0 {
		return got
	}
	if len(got) == 0 {
		t.Fatalf("missing cursor %v", cursor)
	}
	last := got[len(got)-1]
	if last.ID != server.IDPlaySetCursorItem || !bytes.Equal(last.Data, cursor.body(t)) {
		t.Fatalf("last packet %#x %x, want cursor %x", last.ID, last.Data, cursor.body(t))
	}
	return got[:len(got)-1]
}

// Track a real purchase from the exact initial inventory through a
// second visit. A result preview alone must never award the advancement.
func TestVillagerTradeParity(t *testing.T) {
	runMobAirProbe(t, "TradeP", func(view *mobAirProbe) {
		p := view.entityReachProbe
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		enableInventoryClock(p)
		p.command("item replace entity @s weapon.mainhand with wheat 8")
		offer := merchantExamples()["wheat"]
		f := merchantFixture{kind: "villager", region: "plains", profession: "none", level: 1, recipes: []merchantExample{offer}}
		if err := p.client.Command("summon villager 10.5 -60 0.5 {NoAI:1b,NoGravity:1b," + f.source() + "}"); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, p.client, "villager", 10.5, -60, .5)
		f.check(t, p.query(id, nil), false)
		flush := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		var orbs []int32
		orbType, _ := server.EntityTypeID("experience_orb")
		watch := func(pkt conformance.Packet) {
			switch pkt.ID {
			case server.IDPlayUpdateAdvance:
				decodeUpdateAdv(t, pkt.Data, flush)
			case server.IDPlaySpawnEntity:
				r := protocol.NewPacketReader(pkt.Data)
				body, _ := r.VarInt()
				_, _ = r.UUID()
				kind, err := r.VarInt()
				if err == nil && kind == orbType {
					orbs = append(orbs, body)
				}
			}
		}
		traded := func() bool { return flush.prog["minecraft:adventure/trade"]["traded"] }
		open := func(win int32, contents ...tradeCell) {
			t.Helper()
			got := merchantPackets(p, func() { interactEquine(t, p.client, id) }, watch)
			if len(got) != 3 || got[0].ID != server.IDPlayOpenScreen || got[1].ID != server.IDPlayContainerContent || got[2].ID != server.IDPlayMerchantOffers {
				t.Fatalf("merchant opening %v", got)
			}
			r := protocol.NewPacketReader(got[0].Data)
			w, err := r.VarInt()
			menu, me := r.VarInt()
			if err != nil || me != nil || w != win || menu != 19 {
				t.Fatalf("unexpected merchant header %x", got[0].Data)
			}
			if want := tradeContent(t, win, 1, contents, tradeCell{}); !bytes.Equal(got[1].Data, want) {
				t.Fatalf("visit %d content %x want %x", win, got[1].Data, want)
			}
			if want := f.wire(t, win); !bytes.Equal(got[2].Data, want) {
				t.Fatalf("visit %d offers %x want %x", win, got[2].Data, want)
			}
		}
		open(1, tradeCell{30, 8, "wheat"})
		state := int32(1)
		selectTrade := merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, []byte{0}) }, watch)
		verifyTradePackets(t, "select", selectTrade, 1, &state, nil, []tradeCell{{0, 8, "wheat"}, {2, 3, "emerald"}, {slot: 30}})
		if traded() || len(orbs) != 0 {
			t.Fatal("preview paid out rewards")
		}
		result := merchantPackets(p, func() { sendTradeClick(p, 1, state, 2, 0, 0) }, watch)
		result = checkTradeCursor(t, result, tradeCell{0, 3, "emerald"})
		verifyTradePackets(t, "pay", result, 1, &state, nil, []tradeCell{{0, 6, "wheat"}})
		f.xp = 1
		offer.saved["uses"] = int32(1)
		f.check(t, p.query(id, nil), false)
		if !traded() {
			t.Fatal("purchase missing adventure/trade criterion")
		}
		if len(orbs) != 1 {
			t.Fatalf("purchase spawned %d orbs", len(orbs))
		}
		orb := p.query(orbs[0], nil)
		if v, ok := orb["Value"].(int16); !ok || v < 3 || v > 6 {
			t.Fatalf("trade reward %#v", orb["Value"])
		}
		placed := merchantPackets(p, func() { sendTradeClick(p, 1, state, 30, 0, 0) }, watch)
		verifyTradePackets(t, "place", placed, 1, &state, nil, []tradeCell{{30, 3, "emerald"}})
		close := merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{1}) }, watch)
		playerState := int32(2) // Login contents and the wheat placement.
		verifyTradePackets(t, "refund", close, 0, &playerState, []tradeCell{{1, 6, "wheat"}}, []tradeCell{{37, 6, "wheat"}})
		(tradePlan{name: "purchase", inventory: []tradeCell{{0, 3, "emerald"}, {1, 6, "wheat"}}}).checkOwner(p)
		open(2, tradeCell{30, 3, "emerald"}, tradeCell{31, 6, "wheat"})
		if len(orbs) != 1 {
			t.Fatal("reopening awarded experience")
		}
	})
}

func tradeContent(t *testing.T, win, state int32, items []tradeCell, cursor tradeCell) []byte {
	t.Helper()
	var slots [39]tradeCell
	for _, item := range items {
		if item.slot < 0 || item.slot >= len(slots) {
			t.Fatalf("invalid menu slot %d", item.slot)
		}
		slots[item.slot] = item
	}
	var b protocol.Buffer
	b.VarInt(win)
	b.VarInt(state)
	b.VarInt(int32(len(slots)))
	for _, item := range slots {
		b.Raw(item.body(t))
	}
	b.Raw(cursor.body(t))
	return b.Bytes()
}
