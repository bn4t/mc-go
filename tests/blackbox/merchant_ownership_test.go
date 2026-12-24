//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Two buyers switch between a villager and a wandering trader.
// Both viewers see the conversation score before the buyer's menu opens.
func TestMerchantOwnershipParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{"ops.json": opsJSONFor("BookBuy", "PaperBuy")}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			a := joinBoatViewer(t, ctx, host.addr, "BookBuy", 8.5)
			a.command("gamerule minecraft:spawn_mobs false")
			a.command("tick freeze")
			b := joinBoatViewer(t, ctx, host.addr, "PaperBuy", 11.5)
			enableInventoryClock(a)
			a.command("scoreboard objectives add Speak minecraft.custom:minecraft.talked_to_villager")
			a.command("scoreboard objectives setdisplay sidebar Speak")
			for _, p := range []*entityReachProbe{a, b} {
				p.command("gamemode survival")
				p.command("item replace entity @s inventory.0 with wheat 32")
			}
			summon := `summon villager 10.5 -60 .5 {Tags:["shopper"],NoAI:1b,NoGravity:1b,VillagerData:{profession:"farmer",level:2},Offers:{Recipes:[{buy:{id:"wheat",count:3},sell:{id:"emerald",count:1},maxUses:20,rewardExp:0b,priceMultiplier:0.25f}]}}`
			if err := a.client.Command(summon); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, a.client, "villager", 10.5, -60, .5)
			if waitEntityAtBB(t, b.client, "villager", 10.5, -60, .5) != id {
				t.Fatal("wrong entity")
			}

			if err := a.client.Command(`summon wandering_trader 10.5 -60 1.5 {Tags:["other"],NoAI:1b,NoGravity:1b,Offers:{Recipes:[{buy:{id:"wheat",count:2},sell:{id:"book",count:1},rewardExp:0b}]}}`); err != nil {
				t.Fatal(err)
			}
			other := waitEntityAtBB(t, a.client, "wandering_trader", 10.5, -60, 1.5)
			if waitEntityAtBB(t, b.client, "wandering_trader", 10.5, -60, 1.5) != other {
				t.Fatal("observer did not track the other merchant")
			}

			// Compare the exact inventory and offer bytes, with the session's
			// window ID supplied at each opening. Titles are checked separately.
			const initial = "012700000020d4070000000000000000000000000000000000000000000000000000000000000000000000000000"
			const after = "0127000000000000000000000000000000000000000000000000000000000000019f0700001dd40700000000000000000000"
			const fresh = "01d4070300019f0700000000000000000000001400000001000000003e8000000000000002000101"
			const trader = "01d407020001a2080000000000000000000000040000000100000000000000000000000001000000"
			const once = "01d4070300019f0700000000000000010000001400000001000000003e8000000000000002010101"
			const eleven = "01d4070300019f07000000000000000b0000001400000001000000003e80000000000000020b0101"
			opening := func(win int32, content, offers string) string {
				return fmt.Sprintf("open%d 12.%02x%s 34.%02x%s", win, win, content, win, offers)
			}
			score := func(who string, n int32) string {
				var buf protocol.Buffer
				buf.String(who)
				buf.String("Speak")
				buf.VarInt(n)
				buf.Bool(false)
				buf.Bool(false)
				return fmt.Sprintf("6e.%x", buf.Bytes())
			}
			actors := []*entityReachProbe{a, b}
			check := func(label, first, second string) {
				t.Helper()
				var sharedVoice []byte
				for i, p := range actors {
					var got []string
					waitInventoryFrames(p, func(q conformance.Packet) {
						switch q.ID {
						case server.LatestVersion().IDs.PlaySound, server.LatestVersion().IDs.PlaySoundEntity:
							z := int32(4)
							if label == "trader payment" {
								z = 12
							}
							if sound := tradeVoiceAt(t, q, false, z); sound != 0 {
								if i == 0 {
									sharedVoice = q.Data
								} else if !bytes.Equal(q.Data, sharedVoice) {
									t.Fatalf("%s voice changed across viewers %x vs %x", label, sharedVoice, q.Data)
								}
								got = append(got, fmt.Sprintf("voice%d", sound))
							}
							return
						case server.IDPlayOpenScreen:
							r := protocol.NewPacketReader(q.Data)
							win, err := r.VarInt()
							menu, e := r.VarInt()
							if err != nil || e != nil || menu != 19 {
								t.Fatalf("%s unexpected window %x", label, q.Data)
							}
							got = append(got, fmt.Sprintf("open%d", win))
							return
						case server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlayMerchantOffers, server.IDPlayContainerClose, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem, server.IDPlayUpdateScore:
						default:
							return
						}
						got = append(got, fmt.Sprintf("%02x.%x", q.ID, q.Data))
					})
					want := []string{first, second}[i]
					if strings.Join(got, " ") != want {
						t.Fatalf("%s viewer %d received %v, want %q", label, i, got, want)
					}
				}
			}
			use := func(p *entityReachProbe, target int32) { interactEquine(t, p.client, target) }
			selectFirst := func(p *entityReachProbe) { sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, []byte{0}) }

			check("before", "", "")
			use(a, id)
			a1 := score("BookBuy", 1)
			check("first conversation", a1+" "+opening(1, initial, fresh), a1)
			use(a, id)
			check("same buyer", "", "")
			use(b, id)
			check("other buyer", "", "")
			selectFirst(a)
			const pay = "14.0102000020d4070000 14.01030002019f070000 14.0104000300"
			check("first payment", "voice1701 "+pay, "voice1701")
			sendTradeClick(a, 1, 4, 2, 0, 0)
			check("first result", "14.010500001dd4070000 60.019f070000", "")

			use(a, other)
			a2 := score("BookBuy", 2)
			check("return cursor then payment", a2+" 11.01 6c.00019f070000 6c.011dd4070000 "+opening(2, after, trader), a2)
			use(a, other)
			check("repeat trader", "", "")
			use(b, id)
			b1 := score("PaperBuy", 1)
			check("second buyer", b1, b1+" "+opening(1, initial, once))
			selectFirst(a)
			check("trader payment", "voice1734 14.020200001dd4070000 14.0203000201a2080000 14.0204001f00", "voice1734")
			use(a, id)
			check("first merchant occupied", "", "")
			use(b, other)
			check("second merchant occupied", "", "")
			selectFirst(b)
			check("second payment", "", pay)
			sendTradeClick(b, 1, 4, 2, 0, 1)
			check("second purchase", "", "14.0105000002d4070000 14.0106000200 14.010700260a9f070000")
			if err := b.client.Close(); err != nil {
				t.Fatal(err)
			}
			actors = actors[:1]
			waitNoteUsePacket(t, a.ctx, a.client, "buyer departure", func(q conformance.Packet) bool { return q.ID == server.IDPlayPlayerInfoRemove })
			check("release on disconnect", "", "")
			use(a, id)
			a3 := score("BookBuy", 3)
			check("shared uses and XP", a3+" 11.02 6c.011dd4070000 "+opening(3, after, eleven), "")
			sendChatWirePacket(t, a.client, server.IDPlayCloseContainerSB, []byte{3})
			check("final close", "", "")
			(tradePlan{name: "first buyer", inventory: []tradeCell{{0, 1, "emerald"}, {1, 29, "wheat"}}}).checkOwner(a)
		})
	}
}
