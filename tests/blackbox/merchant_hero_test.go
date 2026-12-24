//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/internal/server"
)

// The displayed first cost and the special-price field travel separately.
// Check both fields before spending the adjusted amount. Remove the
// effect after opening to catch any recalculation at click time.
func TestMerchantHeroParity(t *testing.T) {
	runMobAirProbe(t, "HeroTrade", func(probe *mobAirProbe) {
		p := probe.entityReachProbe
		t := p.t
		p.command("gamerule minecraft:spawn_mobs false")
		p.command("gamemode survival")
		enableInventoryClock(p)
		owner := tradeInventory{state: 1}
		for i, tc := range []struct {
			level, hand, first, second, price int32
			trader                            bool
		}{
			{0, 0, 3, 0, 27, false},
			{1, 0, -4, -1, 20, false},
			{2, 1, -5, -1, 19, false},
			{3, 0, -7, -1, 17, false},
			{5, 0, -10, -1, 14, false},
			{10, 0, -17, -1, 7, false},
			{256, 0, -386, -16, 1, false},
			{1, 0, 3, 0, 27, true},
		} {
			t.Logf("level %d hand %d trader %t", tc.level, tc.hand, tc.trader)
			owner.prepare(p, []string{"inventory.0 with wheat 48"})
			if tc.level > 0 {
				p.command(fmt.Sprintf("effect give @s hero_of_the_village infinite %d true", tc.level-1))
			}
			stack := func(name string, n int32) map[string]any {
				return map[string]any{"id": "minecraft:" + name, "count": n}
			}
			f := merchantFixture{kind: "villager", profession: "farmer", region: "plains", level: 2, xp: 11, finalized: true, recipes: []merchantExample{
				{source: `{buy:{id:"wheat",count:24},sell:{id:"emerald",count:2},specialPrice:3,priceMultiplier:0.1f,rewardExp:0b}`, items: "d4071800029f07000000", saved: map[string]any{"buy": stack("wheat", 24), "sell": stack("emerald", 2), "specialPrice": int32(3), "priceMultiplier": float32(.1), "rewardExp": int8(0)}},
				{source: `{buy:{id:"paper",count:1},sell:{id:"book",count:2}}`, items: "a108010002a208000000", saved: map[string]any{"buy": stack("paper", 1), "sell": stack("book", 2)}},
			}}
			extra := `VillagerData:{profession:"farmer",level:2},Xp:11`
			if tc.trader {
				f.kind, f.level, f.xp = "wandering_trader", 1, 0
				extra = "DespawnDelay:1234"
			}
			tag := fmt.Sprintf("hero%d", i)
			cmd := fmt.Sprintf(`summon %s 10.5 -60 .5 {Tags:[%q],NoAI:1b,NoGravity:1b,%s,%s}`, f.kind, tag, extra, f.source())
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, f.kind, 10.5, -60, .5)
			f.check(t, p.query(id, nil), false)
			win, state := int32(i+1), int32(1)
			opened := merchantPackets(p, func() { askMerchant(p, id, tc.hand) })
			f.recipes[0].saved["specialPrice"] = tc.first
			if tc.second != 0 {
				f.recipes[1].saved["specialPrice"] = tc.second
			}
			if len(opened) != 3 || opened[0].ID != server.IDPlayOpenScreen || opened[1].ID != server.IDPlayContainerContent || opened[2].ID != server.IDPlayMerchantOffers || !bytes.Equal(opened[2].Data, f.wire(t, win)) {
				t.Fatalf("opening %+v, want offers %x", opened, f.wire(t, win))
			}
			if tc.level > 0 {
				p.command("effect clear @s hero_of_the_village")
			}
			f.check(t, p.query(id, nil), false)
			selectFirst := merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, []byte{0}) })
			verifyTradePackets(t, "pay", selectFirst, win, &state, nil, []tradeCell{{0, 48, "wheat"}, {2, 2, "emerald"}, {slot: 3}})
			buy := merchantPackets(p, func() { sendTradeClick(p, win, state, 2, 0, 0) })
			left := 48 - tc.price
			slots := []tradeCell{{0, left, "wheat"}}
			if left < tc.price {
				slots = append(slots, tradeCell{slot: 2})
			}
			verifyTradePackets(t, "buy", checkTradeCursor(t, buy, tradeCell{count: 2, kind: "emerald"}), win, &state, nil, slots)
			f.recipes[0].saved["uses"] = int32(1)
			if !tc.trader {
				f.xp++
			}
			f.check(t, p.query(id, nil), false)
			closed := merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(win)}) })
			returned := []tradeCell{{0, 2, "emerald"}, {1, left, "wheat"}}
			owner.verifyClose(p, tradePlan{name: tag, returns: returned, slots: []tradeCell{{36, 2, "emerald"}, {37, left, "wheat"}}, inventory: returned}, closed)
			f.check(t, p.query(id, nil), true)
			p.command("tp @e[tag=" + tag + ",limit=1] 70.5 -60 30.5")
		}
	})
}
