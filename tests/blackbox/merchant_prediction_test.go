//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/hex"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Replay the predictions emitted by an unmodified 26.2 client. In
// particular a purchase changes server state without advancing the
// window revision if every predicted stack and the cursor match.
func TestMerchantPredictionParity(t *testing.T) {
	runMobAirProbe(t, "TradePredict", func(probe *mobAirProbe) {
		p := probe.entityReachProbe
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		enableInventoryClock(p)
		owner := tradeInventory{state: 1}
		owner.prepare(p, []string{"inventory.0 with wheat 11", "inventory.1 with paper 10"})
		if err := p.client.Command(`summon minecraft:villager 10.5 -60 .5 {Tags:["proofsell"],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b,VillagerData:{type:"minecraft:plains",profession:"minecraft:farmer",level:2},Xp:11,Offers:{Recipes:[{buy:{id:"minecraft:wheat",count:2},sell:{id:"minecraft:emerald",count:3},maxUses:4,xp:2,rewardExp:0b},{buy:{id:"minecraft:paper",count:4},buyB:{id:"minecraft:emerald",count:1},sell:{id:"minecraft:book",count:2},maxUses:9,xp:3,rewardExp:0b}]}}`); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, p.client, "villager", 10.5, -60, .5)
		fixture := func(s string) []byte {
			t.Helper()
			b, err := hex.DecodeString(s)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		open := func(contents, offers string) {
			t.Helper()
			got := merchantPackets(p, func() { interactEquine(t, p.client, id) })
			if len(got) != 3 || got[0].ID != server.IDPlayOpenScreen || got[1].ID != server.IDPlayContainerContent || !bytes.Equal(got[1].Data, fixture(contents)) || got[2].ID != server.IDPlayMerchantOffers || !bytes.Equal(got[2].Data, fixture(offers)) {
				t.Fatalf("trade opening %+v, want contents %s, offers %s", got, contents, offers)
			}
		}
		send := func(kind int32, body string) []conformance.Packet {
			t.Helper()
			return merchantPackets(p, func() { sendChatWirePacket(t, p.client, kind, fixture(body)) })
		}
		predict := func(body string) {
			t.Helper()
			if got := send(server.IDPlayClickContainerSB, body); len(got) != 0 {
				t.Fatalf("correction after %s: %+v", body, got)
			}
		}
		open("0101270000000bd40700000aa10800000000000000000000000000000000000000000000000000000000000000000000000000", "0102d4070200039f0700000000000000000000000400000002000000000000000000000000a108040002a2080000019f07010000000000000000000900000003000000000000000000000000020b0101")
		state := int32(1)
		verifyTradePackets(t, "wheat", send(server.IDPlaySelectTradeSB, "00"), 1, &state, nil, []tradeCell{{0, 11, "wheat"}, {2, 3, "emerald"}, {slot: 3}})
		predict("01040002000001000001d407090000019f07030000") // buy once
		predict("0104001e000001001e019f0703000000")           // place the emeralds in hotbar 0
		verifyTradePackets(t, "paper", send(server.IDPlaySelectTradeSB, "01"), 1, &state, nil, []tradeCell{{0, 10, "paper"}, {1, 3, "emerald"}, {2, 2, "book"}, {slot: 4}, {slot: 30}, {38, 9, "wheat"}})
		predict("010a0002000104000001a108020000000200002501a2080400000001019f0701000000") // buy two batches with one shift-click
		plan := tradePlan{name: "two purchases",
			returns:   []tradeCell{{0, 2, "paper"}, {1, 1, "emerald"}},
			slots:     []tradeCell{{36, 2, "paper"}, {37, 1, "emerald"}},
			inventory: []tradeCell{{0, 2, "paper"}, {1, 1, "emerald"}, {7, 4, "book"}, {8, 9, "wheat"}},
		}
		owner.verifyClose(p, plan, send(server.IDPlayCloseContainerSB, "01"))
		// Both use counters and the villager's accumulated XP are in this packet.
		open("02012700000000000000000000000000000000000000000000000000000000000002a1080000019f070000000000000004a208000009d407000000", "0202d4070200039f0700000000000000010000000400000002000000000000000000000000a108040002a2080000019f0701000000000002000000090000000300000000000000000000000002130101")
		if got := send(server.IDPlayCloseContainerSB, "02"); len(got) != 0 {
			t.Fatalf("second close %+v", got)
		}
		plan.checkOwner(p)
	})
}
