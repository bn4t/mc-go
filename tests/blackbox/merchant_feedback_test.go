//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A first cost can trigger a negative response before a valid second
// cost is inserted. The menu sends only its final preview. Test the
// feedback separately from the slots the player eventually sees.
func TestMerchantFeedbackParity(t *testing.T) {
	runMobAirProbe(t, "HearTrade", func(view *mobAirProbe) {
		p := view.entityReachProbe
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		enableInventoryClock(p)
		for i, tc := range []struct{ kind, action string }{
			{"villager", "buy"}, {"wandering_trader", "shift"},
			{"villager", "dual"}, {"wandering_trader", "dual"},
			{"villager", "sold"}, {"villager", "silent"},
			{"villager", "manual"}, {"wandering_trader", "manual"},
			{"villager", "withdraw"}, {"villager", "drag"},
			{"villager", "last"}, {"villager", "swap"},
			{"villager", "split"}, {"wandering_trader", "split"},
			{"villager", "extra"}, {"villager", "empty"},
		} {
			t.Log(tc.kind, tc.action)
			yes, no := int32(1701), int32(1699)
			if tc.kind == "wandering_trader" {
				yes, no = 1734, 1731
			}
			p.command("clear @s")
			switch tc.action {
			case "split", "extra":
				first := 1
				if tc.action == "extra" {
					first = 2
				}
				p.command(fmt.Sprintf("item replace entity @s inventory.0 with wheat %d", first))
				p.command("item replace entity @s inventory.2 with wheat 4")
			default:
				p.command("item replace entity @s inventory.0 with wheat 5")
			}
			p.command("item replace entity @s inventory.1 with paper 3")
			tag := fmt.Sprintf("voice%d", i)
			var offer, extra string
			switch tc.action {
			case "dual":
				offer = `,buyB:{id:"paper",count:1}`
			case "sold":
				offer = ",uses:4"
			case "last":
				offer = ",uses:3"
			case "silent":
				extra = ",Silent:1b"
			}
			cmd := fmt.Sprintf(`summon %s 10.5 -60 .5 {Tags:[%q],NoAI:1b,NoGravity:1b,Offers:{Recipes:[{buy:{id:"wheat",count:2},sell:{id:"emerald",count:3},rewardExp:0b%s}]}%s}`, tc.kind, tag, offer, extra)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, tc.kind, 10.5, -60, .5)
			p.query(id, nil)
			win, state := int32(i+1), int32(1)
			var heard []int32
			var updated, opened bool
			watch := func(q conformance.Packet) {
				if v := tradeVoice(t, q, false); v != 0 {
					if updated {
						t.Fatalf("late merchant response %d", v)
					}
					heard = append(heard, v)
				}
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlayOpenScreen:
					w, err := r.VarInt()
					if err != nil || w != win {
						t.Fatalf("window %d want %d", w, win)
					}
					opened = true
				case server.IDPlayContainerSlot, server.IDPlayContainerContent:
					w, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if w == win {
						rev, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						state = rev
						updated = true
					}
				case server.IDPlayContainerClose:
					t.Fatalf("interrupted trade %x", q.Data)
				}
			}
			expect := func(label string, want ...int32) {
				t.Helper()
				waitInventoryFrames(p, watch)
				if !slices.Equal(heard, want) {
					t.Fatalf("%s voices %v, want %v", label, heard, want)
				}
				heard = nil
				updated = false
			}
			choose := func(want ...int32) {
				t.Helper()
				sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, []byte{0})
				expect("select", want...)
			}
			click := func(slot int, button byte, mode int32, want ...int32) {
				t.Helper()
				sendTradeClick(p, win, state, slot, button, mode)
				expect(fmt.Sprintf("slot %d mode %d state %d", slot, mode, state), want...)
			}
			step := func(n int) { t.Helper(); view.stepWatching(n, watch); expect("step") }
			askMerchant(p, id, 0)
			expect("open")
			if !opened {
				t.Fatal("merchant did not open")
			}
			switch tc.action {
			case "manual":
				click(3, 0, 0)
				click(0, 1, 0, no)
				step(19)
				click(0, 1, 0)
				step(1)
				click(0, 1, 0)
				step(1)
				click(0, 1, 0, yes)
				click(3, 0, 0)
				click(2, 0, 1)
			case "drag":
				click(3, 0, 0)
				click(-999, 0, 5)
				click(0, 1, 5)
				click(1, 1, 5)
				click(-999, 2, 5, yes)
			case "sold":
				choose(no)
				choose()
				click(2, 0, 1)
			case "silent":
				choose()
				choose()
				click(2, 0, 1)
			case "dual":
				choose(no)
				choose()
				step(21)
				choose(yes)
			case "withdraw":
				choose(yes)
				step(21)
				click(0, 0, 1)
				choose(yes)
			case "shift":
				choose(yes)
				step(21)
				click(2, 0, 1, yes)
				choose()
			case "swap":
				choose(yes)
				step(21)
				click(2, 0, 2, yes)
			case "empty":
				choose(yes)
				step(21)
				click(1, 2, 3)
				click(1, 3, 0)
				click(1, 0, 1)
				click(1, 0, 2)
				click(1, 0, 4)
				click(0, 0, 6)
				click(1, 0, 0, yes)
			case "split":
				choose(no)
				step(21)
				click(2, 0, 0, yes)
			case "last", "buy", "extra":
				choose(yes)
				step(21)
				click(2, 0, 0, yes)
			}
			sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(win)})
			expect("close")
			p.command("tp @e[tag=" + tag + ",limit=1] 70.5 -60 30.5")
		}
	})
}

// The delay measures unoccupied entity ticks. Both a regular trader
// and one with NoAI stay through a longer trade, then disappear on the
// same tick after closing, even with PersistenceRequired set.
func TestMerchantDespawnParity(t *testing.T) {
	runMobAirProbe(t, "WaitBuy", func(view *mobAirProbe) {
		p := view.entityReachProbe
		t := p.t
		p.command("gamerule minecraft:spawn_mobs false")
		p.command("gamemode survival")
		enableInventoryClock(p)
		for i, flags := range []string{"NoAI:1b,", ""} {
			tag := fmt.Sprintf("timed%d", i)
			cmd := fmt.Sprintf(`summon wandering_trader 10.5 -60 .5 {%sTags:[%q],NoGravity:1b,Silent:1b,PersistenceRequired:1b,DespawnDelay:5,Offers:{Recipes:[{buy:{id:"wheat",count:24},sell:{id:"emerald",count:3}}]}}`, flags, tag)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, "wandering_trader", 10.5, -60, .5)
			removed := 0
			watch := func(q conformance.Packet) {
				if q.ID == server.IDPlayContainerClose {
					t.Fatalf("trader closed the buyer's menu %x", q.Data)
				}
				if q.ID != server.IDPlayRemoveEntity {
					return
				}
				r := protocol.NewPacketReader(q.Data)
				n, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				for range n {
					eid, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if eid == id {
						removed++
					}
				}
			}
			delay := func(want int32) {
				t.Helper()
				if removed != 0 {
					t.Fatalf("%s early disappearance", tag)
				}
				data := p.query(id, watch)
				if data["DespawnDelay"] != want {
					t.Fatalf("%s despawn delay %v want %d", tag, data["DespawnDelay"], want)
				}
			}
			delay(5)
			open := merchantPackets(p, func() { askMerchant(p, id, 0) }, watch)
			if len(open) != 3 || open[0].ID != server.IDPlayOpenScreen || open[1].ID != server.IDPlayContainerContent || open[2].ID != server.IDPlayMerchantOffers {
				t.Fatal(open)
			}
			view.stepWatching(7, watch)
			delay(5)
			if got := merchantPackets(p, func() { sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, []byte{byte(i + 1)}) }, watch); len(got) > 0 {
				t.Fatal(got)
			}
			delay(5)
			view.stepWatching(4, watch)
			delay(1)
			view.stepWatching(1, watch)
			waitInventoryFrames(p, watch)
			if removed != 1 {
				t.Fatalf("%s removals %d, want one at delay zero", tag, removed)
			}
			seen := false
			for _, q := range p.command(`execute unless entity @e[tag=` + tag + `] run tellraw @s "trader-gone"`) {
				if compactSaveLiteralToken(q, "trader-gone") {
					seen = true
				}
			}
			if !seen {
				t.Fatal("expired merchant still selected")
			}
		}
	})
}
