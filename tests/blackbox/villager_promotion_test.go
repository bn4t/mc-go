//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A qualifying purchase changes XP immediately. Promotion waits for
// forty AI ticks without a buyer and appends the next level's stock.
func TestVillagerPromotionParity(t *testing.T) {
	runMobAirProbe(t, "CareerTick", func(view *mobAirProbe) {
		p := view.entityReachProbe
		t := p.t
		p.command("gamerule minecraft:spawn_mobs false")
		p.command("gamemode survival")
		enableInventoryClock(p)
		var win int32
		for i, tc := range []struct {
			level, xp     int32
			noAI, advance bool
		}{
			{1, 8, false, true}, {2, 68, false, true}, {3, 149, false, true}, {4, 249, false, true},
			{2, 67, false, false}, {5, 299, false, false}, {1, 8, true, false},
		} {
			t.Logf("case %d farmer level %d, XP %d, no AI %t", i, tc.level, tc.xp, tc.noAI)
			p.command("clear @s")
			p.command("item replace entity @s inventory.0 with wheat 64")
			movingBorderReply(t, p.command("random reset * 12345 false false"), "commands.random.reset.all.success")
			f := gossipFixture()
			f.level, f.xp = tc.level, tc.xp
			flag := ""
			if tc.noAI {
				flag = "NoAI:1b,"
			}
			tag := fmt.Sprintf("promo%d", i)
			cmd := fmt.Sprintf(`summon villager 10.5 -60 .5 {%sTags:[%q],NoGravity:1b,Silent:1b,PersistenceRequired:1b,VillagerData:{type:"plains",profession:"farmer",level:%d},Xp:%d,%s}`, flag, tag, tc.level, tc.xp, f.source())
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, "villager", 10.5, -60, .5)
			f.check(t, p.query(id, nil), false)
			win++
			checkGossipOpen(t, merchantPackets(p, func() { askMerchant(p, id, 0) }), f, win, 2)
			state := int32(1)
			pay := merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, []byte{0}) })
			verifyTradePackets(t, "pay", pay, win, &state, nil, []tradeCell{{0, 64, "wheat"}, {2, 3, "emerald"}, {slot: 3}})
			buy := merchantPackets(p, func() { sendTradeClick(p, win, state, 2, 0, 0) })
			verifyTradePackets(t, "buy", checkTradeCursor(t, buy, tradeCell{count: 3, kind: "emerald"}), win, &state, nil, []tradeCell{{0, 44, "wheat"}})
			f.recipes[0].saved["uses"] = int32(1)
			f.xp += 2
			f.check(t, p.query(id, nil), false)

			var meta [][]byte
			watch := func(q conformance.Packet) {
				if q.ID != server.IDPlayEntityMetadata {
					return
				}
				r := protocol.NewPacketReader(q.Data)
				eid, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if eid == id {
					meta = append(meta, bytes.Clone(q.Data[len(q.Data)-r.Remaining():]))
				}
			}
			check := func(closed bool, duration int32, levelChange bool) {
				t.Helper()
				// World age can advance before the tracker finishes publishing
				// this tick. Wait for player frames without stepping the world.
				waitInventoryFrames(p, watch)
				d := p.query(id, watch)
				f.check(t, d, closed)
				var effects any
				if duration > 0 {
					effects = nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:regeneration", "duration": duration, "show_icon": int8(1)}}}
				}
				if !reflect.DeepEqual(d["active_effects"], effects) {
					t.Fatalf("tick %d effects %#v, want %#v", view.tick, d["active_effects"], effects)
				}
				var want [][]byte
				if levelChange {
					want = [][]byte{{10, 17, 1, 28, 0xff, 0xcd, 0x5c, 0xab, 19, 18, 2, 5, byte(f.level), 0xff}}
				}
				if !reflect.DeepEqual(meta, want) {
					t.Fatalf("tick %d metadata %x want %x", view.tick, meta, want)
				}
				meta = nil
			}
			if i == 0 {
				view.stepWatching(41, watch)
			} else {
				view.stepWatching(1, watch)
			}
			check(false, 0, false)
			merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(win)}) }, watch)
			check(true, 0, false)
			if i == 1 {
				// Reopening halfway through the delay pauses the
				// remaining ticks. Closing resumes the same countdown.
				view.stepWatching(19, watch)
				check(true, 0, false)
				win++
				checkGossipOpen(t, merchantPackets(p, func() { askMerchant(p, id, 0) }, watch), f, win, 0)
				view.stepWatching(21, watch)
				check(false, 0, false)
				merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(win)}) }, watch)
				view.stepWatching(20, watch)
			} else {
				view.stepWatching(39, watch)
			}
			check(true, 0, false)
			view.stepWatching(1, watch)
			next := int32(13314)
			ticks := int32(0)
			if tc.advance {
				f.level++
				cases := seededFarmerMarkets()
				j := slices.IndexFunc(cases, func(c seededMarket) bool { return c.level == f.level && c.seed == 12345 })
				if j < 0 {
					t.Fatal("no measured farmer offers")
				}
				f.recipes = append(f.recipes, cases[j].offers...)
				next = cases[j].next
				ticks = 200
			}
			check(true, ticks, tc.advance)
			view.stepWatching(1, watch)
			check(true, max(0, ticks-1), false)
			seq := fmt.Sprintf("minecraft:trade_set/farmer/level_%d", tc.level+1)
			checkRandomSequenceCommand(t, p.client, "random value 0..999999 "+seq, "commands.random.sample.success", next)
			win++
			checkGossipOpen(t, merchantPackets(p, func() { askMerchant(p, id, 1) }), f, win, 0)
			merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(win)}) })
			p.command("tp @e[tag=" + tag + ",limit=1] 70.5 -60 30.5")
		}
	})
}
