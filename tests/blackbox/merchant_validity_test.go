//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Keep the world frozen. Open menus still track the buyer each player
// frame. A position edit only changes reach, while teleporting the
// merchant interrupts even an in-range trade.
func TestMerchantValidityParity(t *testing.T) {
	runMobAirProbe(t, "ShopReach", func(view *mobAirProbe) {
		p := view.entityReachProbe
		t := p.t
		p.command("gamerule minecraft:spawn_mobs false")
		p.command("gamemode survival")
		enableInventoryClock(p)
		owner := tradeInventory{state: 1}
		for i, tc := range []struct {
			kind, action string
			reach        int
			buy          bool
		}{
			{"villager", "teleport", 3, false},
			{"wandering_trader", "merchant", 3, false},
			{"villager", "kill", 3, true},
			{"wandering_trader", "kill", 3, true},
			{"villager", "merchant", 1, true},
			{"villager", "merchant", 5, true},
			{"villager", "buyer", 3, true},
			{"wandering_trader", "buyer", 3, true},
		} {
			t.Logf("%s %s reach %d", tc.kind, tc.action, tc.reach)
			owner.prepare(p, []string{"inventory.0 with wheat 12"})
			tag := fmt.Sprintf("range%d", i)
			cmd := fmt.Sprintf(`summon %s 10.5 -60 .5 {Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b,Offers:{Recipes:[{buy:{id:"wheat",count:2},sell:{id:"emerald",count:3},rewardExp:0b}]}}`, tc.kind, tag)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, tc.kind, 10.5, -60, .5)
			p.query(id, nil)
			opened := merchantPackets(p, func() { interactEquine(t, p.client, id) })
			if len(opened) != 3 || opened[0].ID != server.IDPlayOpenScreen || opened[1].ID != server.IDPlayContainerContent || opened[2].ID != server.IDPlayMerchantOffers {
				t.Fatalf("opening %+v", opened)
			}
			win, state := int32(i+1), int32(1)
			paid := merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, []byte{0}) })
			verifyTradePackets(t, tag+" payment", paid, win, &state, nil, []tradeCell{{0, 12, "wheat"}, {2, 3, "emerald"}, {slot: 3}})
			plan := tradePlan{name: tag, returns: []tradeCell{{0, 12, "wheat"}}, slots: []tradeCell{{36, 12, "wheat"}}, inventory: []tradeCell{{0, 12, "wheat"}}}
			if tc.buy {
				purchase := merchantPackets(p, func() { sendTradeClick(p, win, state, 2, 0, 0) })
				slots := checkTradeCursor(t, purchase, tradeCell{count: 3, kind: "emerald"})
				verifyTradePackets(t, tag+" buy", slots, win, &state, nil, []tradeCell{{0, 10, "wheat"}})
				plan.returns = []tradeCell{{0, 3, "emerald"}, {1, 10, "wheat"}}
				plan.slots = []tradeCell{{36, 3, "emerald"}, {37, 10, "wheat"}}
				plan.inventory = plan.returns
			}
			selector := "@e[tag=" + tag + ",limit=1]"
			command := func(cmd string) []conformance.Packet {
				t.Helper()
				return merchantPackets(p, func() {
					if err := p.client.Command(cmd); err != nil {
						t.Fatal(err)
					}
				})
			}
			stay := func(cmd string) {
				t.Helper()
				if got := command(cmd); len(got) != 0 {
					t.Fatalf("premature close after %s: %+v", cmd, got)
				}
				(tradePlan{name: tag + " while paying"}).checkOwner(p)
			}
			position := func(target int32, want float64) {
				t.Helper()
				x := entityVectorBB(t, p.query(target, nil), "Pos")[0]
				if math.Abs(x-want) > 1e-6 {
					t.Fatalf("target %d x=%g want %g", target, x, want)
				}
			}
			var end string
			switch tc.action {
			case "kill":
				end = "kill " + selector
			case "teleport":
				end = "tp " + selector + " 10.51 -60 .5"
			case "buyer":
				stay("tp @s 8.49 -60 .5")
				stay("tp @s 3.21 -60 .5")
				position(p.client.EntityID, 3.21)
				end = "tp @s 3.19 -60 .5"
			case "merchant":
				if tc.reach != 3 {
					stay(fmt.Sprintf("attribute @s entity_interaction_range base set %d", tc.reach))
				}
				move := "data merge entity " + selector + " {Pos:[%d.%dd,-60d,0.5d]}"
				limit := 12 + tc.reach
				stay(fmt.Sprintf(move, limit, 79))
				position(id, float64(limit)+.79)
				end = fmt.Sprintf(move, limit, 81)
			}
			closed := command(end)
			var packet protocol.Buffer
			packet.VarInt(win)
			if len(closed) == 0 || closed[0].ID != server.IDPlayContainerClose || !bytes.Equal(closed[0].Data, packet.Bytes()) {
				t.Fatalf("close after %q: %+v", end, closed)
			}
			owner.verifyClose(p, plan, closed[1:])
			if tc.reach != 3 {
				p.command("attribute @s entity_interaction_range base set 3")
			}
			if tc.action == "buyer" {
				p.command("tp @s 8.5 -60 .5")
			}
		}
	})
}
