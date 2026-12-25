//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// A selection changes neither displayed stacks nor revisions. The item
// later removed through the player inventory reveals the selected index.
func TestMerchantBundleSelectionWireParity(t *testing.T) {
	runMobAirProbe(t, "OfferBundle", func(p *mobAirProbe) {
		t, m, c := p.t, p.entityReachProbe, p.client
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		enableInventoryClock(m)
		stone := server.ItemStack{ID: world.ItemIDs["stone"], Count: 4}
		dirt := server.ItemStack{ID: world.ItemIDs["dirt"], Count: 3}
		empty := server.ItemStack{}
		bundle := func(items ...server.ItemStack) server.ItemStack {
			return expectedBundleStack(t, "blue_bundle", items...)
		}
		const stack = `minecraft:blue_bundle[bundle_contents=[{id:"minecraft:stone",count:4},{id:"minecraft:dirt",count:3}]]`
		p.command("item replace entity @s hotbar.1 with " + stack)
		p.command("item replace entity @s inventory.1 with " + stack)
		v := &crafterMenuViewer{peer: c}
		slots := map[int32]server.ItemStack{10: bundle(stone, dirt), 37: bundle(stone, dirt)}
		v.stalePlayerPickup(t, 9, empty, slots)
		tag := "merbundle"
		cmd := fmt.Sprintf(`summon villager 10.5 -60 .5 {Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b,Offers:{Recipes:[%s]}}`, tag, switchingTradePlan().recipes)
		if err := p.client.Command(cmd); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, p.client, "villager", 10.5, -60, .5)
		p.query(id, nil)
		opening := merchantPackets(p.entityReachProbe, func() { interactEquine(t, p.client, id) })
		if len(opening) != 3 || opening[0].ID != server.IDPlayOpenScreen || opening[1].ID != server.IDPlayContainerContent || opening[2].ID != server.IDPlayMerchantOffers {
			t.Fatalf("%s opening %+v", tag, opening)
		}
		r := protocol.NewPacketReader(opening[1].Data)
		win, a := r.VarInt()
		state, b := r.VarInt()
		size, d := r.VarInt()
		if a != nil || b != nil || d != nil || win != 1 || state != 1 || size != 39 {
			t.Fatalf("initial menu %x", opening[1].Data)
		}

		for slot := int32(0); slot <= size; slot++ {
			got, err := readSlotBB(r)
			want := empty
			if slot == 4 || slot == 31 {
				want = bundle(stone, dirt)
			}
			if err != nil || stackKey(got) != stackKey(want) {
				t.Fatalf("merchant slot %d got %s (%v), want %s", slot, stackKey(got), err, stackKey(want))
			}
		}
		if r.Remaining() != 0 {
			t.Fatalf("trailing menu data %x", opening[1].Data)
		}
		selectItem := func(slot, index int32) {
			t.Helper()
			got := merchantPackets(m, func() {
				var choice protocol.Buffer
				choice.VarInt(slot)
				choice.VarInt(index)
				sendChatWirePacket(t, c, server.IDPlayBundleItemSelectedSB, choice.Bytes())
			})
			if len(got) != 0 {
				t.Fatalf("selection %d/%d got %v", slot, index, got)
			}
		}
		selectItem(31, 1)
		selectItem(4, 1)
		p.command("gamemode spectator")
		selectItem(4, 1)
		selectItem(39, 0)
		selectItem(-1, 0)
		p.command("gamemode survival")
		got := merchantPackets(m, func() {
			var close protocol.Buffer
			close.VarInt(win)
			sendChatWirePacket(t, c, server.IDPlayCloseContainerSB, close.Bytes())
		})
		if len(got) != 0 {
			t.Fatalf("close %v", got)
		}
		v.sendPredictedClick(t, v.state, 37, 1, 0, empty, false, nil)
		slots[37] = bundle(stone)
		checkBundleReply(m, v, 46, slots, "selected through merchant", dirt, "slot0", "slot37", "cursor")
		v.sendPredictedClick(t, v.state, 37, 0, 0, empty, false, nil)
		slots[37] = bundle(dirt, stone)
		checkBundleReply(m, v, 46, slots, "put back", empty, "slot0", "slot37")
		v.sendPredictedClick(t, v.state, 10, 1, 0, empty, false, nil)
		slots[10] = bundle(dirt)
		checkBundleReply(m, v, 46, slots, "toggled as spectator", stone, "slot0", "slot10", "cursor")
	})
}
