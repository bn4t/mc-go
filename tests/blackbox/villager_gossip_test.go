//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Gossip list order varies across server processes. Compare by target
// and type while retaining the exact NBT types, values and row counts.
type gossipEntry struct {
	kind  string
	value int32
}

func gossipSNBT(name string, rows []gossipEntry, foreign bool) string {
	target := uuidIntArray(server.OfflineUUID(name))
	var tags []string
	for _, row := range rows {
		tags = append(tags, fmt.Sprintf(`{Target:%s,Type:%q,Value:%d}`, target, row.kind, row.value))
	}
	if foreign {
		tags = append(tags, `{Target:[I;10,20,30,40],Type:"major_negative",Value:100}`)
	}
	return "Gossips:[" + strings.Join(tags, ",") + "]"
}
func checkGossip(t *testing.T, data map[string]any, name string, want map[string]int32, foreign bool, day int64) {
	t.Helper()
	list, ok := data["Gossips"].(nbt.List)
	if !ok || data["LastGossipDecay"] != day || len(list.Items) > 0 && list.Elem != nbt.TagCompound || len(list.Items) == 0 && list.Elem != 0 {
		t.Fatalf("gossips %#v clock %#v, want %#v at %d", data["Gossips"], data["LastGossipDecay"], want, day)
	}
	id := server.OfflineUUID(name)
	target := make([]int32, 4)
	for i := range target {
		target[i] = int32(binary.BigEndian.Uint32(id[i*4:]))
	}
	have := map[string]int32{}
	for _, raw := range list.Items {
		row, _ := raw.(map[string]any)
		words, _ := row["Target"].([]int32)
		kind, _ := row["Type"].(string)
		value, numeric := row["Value"].(int32)
		if len(row) != 3 || kind == "" || !numeric {
			t.Fatalf("malformed gossip %#v", raw)
		}
		if foreign && slices.Equal(words, []int32{10, 20, 30, 40}) && kind == "major_negative" && value == 100 {
			foreign = false
			continue
		}
		if _, dup := have[kind]; dup || !slices.Equal(words, target) {
			t.Fatalf("unexpected target or duplicate gossip %#v", raw)
		}
		have[kind] = value
	}
	if foreign || !maps.Equal(have, want) {
		t.Fatalf("gossips %#v for %s, want %v, missing foreign record %t", list, name, want, foreign)
	}
}

func gossipFixture() merchantFixture {
	return merchantFixture{kind: "villager", profession: "farmer", region: "plains", level: 2, xp: 2, finalized: true, recipes: []merchantExample{{
		source: `{buy:{id:"wheat",count:18},sell:{id:"emerald",count:3},xp:2,maxUses:8,rewardExp:0b,specialPrice:2,priceMultiplier:0.2f}`,
		items:  "d4071200039f07000000",
		saved:  map[string]any{"buy": map[string]any{"id": "minecraft:wheat", "count": int32(18)}, "sell": map[string]any{"id": "minecraft:emerald", "count": int32(3)}, "xp": int32(2), "maxUses": int32(8), "rewardExp": int8(0), "specialPrice": int32(2), "priceMultiplier": float32(.2)},
	}}}
}

func checkGossipOpen(t *testing.T, packets []conformance.Packet, f merchantFixture, win, price int32) {
	t.Helper()
	if price == 0 {
		delete(f.recipes[0].saved, "specialPrice")
	} else {
		f.recipes[0].saved["specialPrice"] = price
	}
	expected := f.wire(t, win)
	if len(packets) != 3 || packets[0].ID != server.IDPlayOpenScreen || packets[1].ID != server.IDPlayContainerContent || packets[2].ID != server.IDPlayMerchantOffers || !bytes.Equal(packets[2].Data, expected) {
		t.Fatalf("opening %+v, want offers %x", packets, expected)
	}
}

func TestVillagerReputationParity(t *testing.T) {
	const buyer = "CareerBuy"
	runMobAirProbe(t, buyer, func(view *mobAirProbe) {
		p := view.entityReachProbe
		t := p.t
		p.command("gamerule minecraft:spawn_mobs false")
		p.command("gamemode survival")
		enableInventoryClock(p)
		for i, tc := range []struct {
			rows               []gossipEntry
			first, uses, again int32
			foreign            bool
		}{
			{[]gossipEntry{{"major_negative", 7}}, 9, 2, 7, false},
			{[]gossipEntry{{"minor_negative", 7}}, 4, 2, 1, false},
			{[]gossipEntry{{"minor_positive", 7}}, 1, 3, -1, false},
			{[]gossipEntry{{"major_positive", 7}}, -5, 4, -7, false},
			{[]gossipEntry{{"trading", 7}}, 1, 3, -1, false},
			{[]gossipEntry{{"trading", 1}, {"minor_positive", 0}, {"major_negative", -1}}, 2, 3, 0, false},
			{[]gossipEntry{{"trading", 60}, {"major_positive", 70}, {"major_negative", 121}}, 41, 1, 46, false},
			{[]gossipEntry{{"trading", 4}, {"trading", 8}, {"minor_positive", 3}, {"minor_positive", 9}}, -1, 3, -3, false},
			{[]gossipEntry{{"trading", 24}, {"minor_positive", 25}, {"major_negative", 10}, {"minor_negative", 20}, {"major_positive", 20}}, -13, 8, -16, false},
			{[]gossipEntry{{"major_negative", 7}, {"invalid", 4}, {"trading", 9}}, 8, 2, 5, false},
			{[]gossipEntry{{"trading", 2}, {"minor_negative", 4}, {"major_positive", 20}, {"minor_positive", 9}, {"major_negative", 5}}, -14, 8, -16, true},
			{nil, 2, 3, 0, true},
		} {
			t.Log(i, tc.rows)
			before := map[string]int32{}
			for _, row := range tc.rows {
				if row.kind != "invalid" && row.value > 0 {
					before[row.kind] = row.value
				}
			}
			after := maps.Clone(before)
			after["trading"] = min(int32(25), before["trading"]+2)
			p.command("clear @s")
			p.command("item replace entity @s inventory.0 with wheat 64")
			tag := fmt.Sprintf("gossip%d", i)
			f := gossipFixture()
			cmd := fmt.Sprintf(`summon villager 10.5 -60 .5 {Tags:[%q],NoGravity:1b,Silent:1b,PersistenceRequired:1b,VillagerData:{profession:"farmer",level:2},Xp:2,%s,%s}`, tag, gossipSNBT(buyer, tc.rows, tc.foreign), f.source())
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, f.kind, 10.5, -60, .5)
			events := 0
			watch := func(q conformance.Packet) {
				if q.ID == server.IDPlayEntityEvent {
					r := protocol.NewPacketReader(q.Data)
					eid, err := r.Int()
					if err != nil {
						t.Fatal(err)
					}
					if eid == id {
						if len(q.Data) != 5 || q.Data[4] != 14 {
							t.Fatalf("unexpected event %x", q.Data)
						}
						events++
					}
				}
				if q.ID == server.IDPlayContainerClose {
					t.Fatalf("merchant closed %x", q.Data)
				}
			}
			verify := func(g map[string]int32, clock int64, count int, closed bool) {
				t.Helper()
				d := p.query(id, watch)
				checkGossip(t, d, buyer, g, tc.foreign, clock)
				f.check(t, d, closed)
				if events != count {
					t.Fatalf("trade events %d want %d", events, count)
				}
			}
			win, state := int32(2*i+1), int32(1)
			verify(before, 0, 0, false)
			open := func(price int32) {
				t.Helper()
				checkGossipOpen(t, merchantPackets(p, func() { askMerchant(p, id, 0) }, watch), f, win, price)
			}
			closeMenu := func() {
				sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(win)})
				waitInventoryFrames(p, watch)
			}
			open(tc.first)
			verify(before, 0, 0, false)
			pay := merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, []byte{0}) }, watch)
			verifyTradePackets(t, "pay", pay, win, &state, nil, []tradeCell{{0, 64, "wheat"}, {2, 3, "emerald"}, {slot: 3}})
			buy := merchantPackets(p, func() { sendTradeClick(p, win, state, 2, 0, 1) }, watch)
			left := int32(64) - tc.uses*(18+tc.first)
			verifyTradePackets(t, "purchase", buy, win, &state, nil, []tradeCell{{0, left, "wheat"}, {slot: 2}, {38, 3 * tc.uses, "emerald"}})
			f.recipes[0].saved["uses"] = tc.uses
			f.xp += tc.uses * 2
			verify(before, 0, 0, false)
			view.stepWatching(1, watch)
			day := view.start + int64(view.tick)
			verify(after, day, 1, false)
			closeMenu()
			verify(after, day, 1, true)
			view.stepWatching(1, watch)
			win++
			open(tc.again)
			verify(after, day, 1, false)
			closeMenu()
			verify(after, day, 1, true)
			p.command("tp @e[tag=" + tag + ",limit=1] 70.5 -60 30.5")
		}
	})
}

func TestVillagerGossipTickParity(t *testing.T) {
	const buyer = "CreditTick"
	runMobAirProbe(t, buyer, func(view *mobAirProbe) {
		p := view.entityReachProbe
		t := p.t
		p.command("gamerule minecraft:spawn_mobs false")
		p.command("gamemode survival")
		enableInventoryClock(p)
		for i, tc := range []struct {
			job            string
			noAI, deadline bool
		}{
			{"farmer", true, true}, {"farmer", false, true}, {"none", false, false}, {"nitwit", false, false}, {"none", true, false},
		} {
			start := view.start + int64(view.tick)
			tag := fmt.Sprintf("credit%d", i)
			day := int64(0)
			if tc.deadline {
				day = start - 23998
			}
			flag := ""
			if tc.noAI {
				flag = "NoAI:1b,"
			}
			p.command("clear @s")
			p.command("item replace entity @s inventory.0 with wheat 64")
			rows := []gossipEntry{{"major_negative", 12}, {"minor_negative", 21}, {"trading", 4}}
			g := map[string]int32{"major_negative": 12, "minor_negative": 21, "trading": 4}
			f := gossipFixture()
			f.profession = tc.job
			cmd := fmt.Sprintf(`summon villager 10.5 -60 .5 {%sTags:[%q],NoGravity:1b,Silent:1b,PersistenceRequired:1b,VillagerData:{profession:%q,level:2},Xp:2,%s,LastGossipDecay:%dL,%s}`, flag, tag, tc.job, gossipSNBT(buyer, rows, false), day, f.source())
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, f.kind, 10.5, -60, .5)
			win, state := int32(i+1), int32(1)
			var got []string
			watch := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayEntityEvent:
					r := protocol.NewPacketReader(q.Data)
					eid, err := r.Int()
					if err != nil {
						t.Fatal(err)
					}
					if eid == id {
						got = append(got, fmt.Sprintf("event%x", q.Data[4:]))
					}
				case server.IDPlayContainerClose:
					if !bytes.Equal(q.Data, []byte{byte(win)}) {
						t.Fatalf("wrong close %x", q.Data)
					}
					got = append(got, "close")
				}
			}
			closed := false
			check := func(want ...string) {
				t.Helper()
				d := p.query(id, watch)
				checkGossip(t, d, buyer, g, false, day)
				f.check(t, d, closed)
				if !slices.Equal(got, want) {
					t.Fatalf("case %d tick %d events %v want %v", i, view.start+int64(view.tick)-start, got, want)
				}
				got = nil
			}
			check()
			checkGossipOpen(t, merchantPackets(p, func() { askMerchant(p, id, 0) }, watch), f, win, 18)
			pay := merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, []byte{0}) }, watch)
			verifyTradePackets(t, "pay", pay, win, &state, nil, []tradeCell{{0, 64, "wheat"}, {2, 3, "emerald"}, {slot: 3}})
			buy := merchantPackets(p, func() { sendTradeClick(p, win, state, 2, 0, 0) }, watch)
			verifyTradePackets(t, "buy", checkTradeCursor(t, buy, tradeCell{count: 3, kind: "emerald"}), win, &state, nil, []tradeCell{{0, 28, "wheat"}, {slot: 2}})
			f.recipes[0].saved["uses"] = int32(1)
			f.xp += 2
			check()
			view.stepWatching(1, watch)
			if day == 0 {
				day = start + 1
			}
			var want []string
			if !tc.noAI {
				g["trading"] = 6
				want = append(want, "event0e")
				if tc.job == "none" {
					closed = true
					want = append(want, "close")
				}
			}
			if closed {
				// The AI tick stops trading and resets the quote. The
				// buyer checks menu validity on its own player tick,
				// which continues even while the world stays frozen.
				d := p.query(id, watch)
				f.check(t, d, true)
				checkGossip(t, d, buyer, g, false, day)
				if len(got) == 0 || got[0] != "event0e" {
					t.Fatalf("purchase tick events %v", got)
				}
				waitInventoryFrames(p, watch)
			}
			check(want...)
			view.stepWatching(1, watch)
			if tc.deadline {
				day = start + 2
				g = map[string]int32{"major_negative": 2, "trading": g["trading"] - 2}
			}
			check()
			if !closed {
				sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(win)})
				closed = true
			}
			waitInventoryFrames(p, watch)
			check()
			edit := func(changes string) {
				if err := p.client.Command("data merge entity @e[tag=" + tag + ",limit=1] {" + changes + "}"); err != nil {
					t.Fatal(err)
				}
				waitInventoryFrames(p, watch)
				check()
			}
			if tc.noAI {
				edit("NoAI:0b")
			}
			view.stepWatching(1, watch)
			if tc.noAI {
				g["trading"] += 2
				check("event0e")
			} else {
				check()
			}
			if i == 0 {
				g = map[string]int32{"major_positive": 20, "minor_positive": 3, "trading": 5}
				day = -50000
				edit(gossipSNBT(buyer, []gossipEntry{{"major_positive", 20}, {"minor_positive", 3}, {"trading", 5}}, false) + ",LastGossipDecay:-50000L")
				view.stepWatching(1, watch)
				day = start + 4
				g = map[string]int32{"major_positive": 20, "minor_positive": 2, "trading": 3}
				check()
				g = nil
				edit("Gossips:[]")
			}
			p.command("tp @e[tag=" + tag + ",limit=1] 70.5 -60 30.5")
		}
	})
}

// A real vanilla save supplies the first quote. Replace the complete
// gossip list on Go and check both the next quote and the cold return.
func TestVillagerGossipNativeHandoff(t *testing.T) {
	const buyer = "ColdGossip"
	const tag = "saved_gossip"
	h := mobHandoff{name: buyer, kind: "villager", tag: tag}
	f := gossipFixture()
	day := int64(34359738371)
	rows := []gossipEntry{{"minor_negative", 7}, {"trading", 4}, {"major_positive", 7}}
	want := map[string]int32{"minor_negative": 7, "trading": 4, "major_positive": 7}
	h.check = func(d map[string]any) { f.check(t, d, false); checkGossip(t, d, buyer, want, true, day) }
	h.create = func(p *entityReachProbe) int32 {
		cmd := fmt.Sprintf(`summon villager 8.5 -60 9.5 {Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b,VillagerData:{profession:"farmer",level:2},Xp:2,%s,LastGossipDecay:%dL,%s}`, tag, gossipSNBT(buyer, rows, true), day, f.source())
		if err := p.client.Command(cmd); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, f.kind, 8.5, -60, 9.5)
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		quote := func(win, price int32) {
			var packets []conformance.Packet
			askMerchant(p, id, 0)
			live := p.query(id, func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayOpenScreen, server.IDPlayContainerContent, server.IDPlayMerchantOffers, server.IDPlayContainerClose:
					packets = append(packets, q)
				}
			})
			checkGossipOpen(t, packets, f, win, price)
			h.check(live)
			sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(win)})
			delete(f.recipes[0].saved, "specialPrice")
			h.check(p.query(id, nil))
		}
		if phase == "Go" {
			quote(1, -4)
			day += 23
			rows = []gossipEntry{{"major_negative", 8}, {"minor_positive", 9}}
			want = map[string]int32{"major_negative": 8, "minor_positive": 9}
			p.command(fmt.Sprintf("data merge entity @e[tag=%s,limit=1] {%s,LastGossipDecay:%dL}", tag, gossipSNBT(buyer, rows, true), day))
			h.check(p.query(id, nil))
			quote(2, 7)
		} else {
			quote(1, 7)
		}
	}
	h.run(t)
}
