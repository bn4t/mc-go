//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// A selection is invisible in a slot update. The item extracted by the
// other viewer distinguishes shared selection from a per-window index.
func TestSharedBundleSelectionWireParity(t *testing.T) {
	const aName, bName = "ShareBundleA", "ShareBundleB"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(aName, bName)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			join := func(name string, x float64) *entityReachProbe {
				c := compactSaveOpen(t, ctx, host.addr, 776, name)
				placeNoteUsePlayer(t, ctx, c, [3]float64{x, -60, .5})
				return &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
			}
			a, b := join(aName, .5), join(bName, 2.5)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			movingBorderReply(t, a.command("setblock 1 -60 0 chest"), "commands.setblock.success")
			stone := server.ItemStack{ID: world.ItemIDs["stone"], Count: 4}
			dirt := server.ItemStack{ID: world.ItemIDs["dirt"], Count: 3}
			bundle := func(items ...server.ItemStack) server.ItemStack { return expectedBundleStack(t, "bundle", items...) }
			slots := map[int32]server.ItemStack{}
			for i := range 3 {
				slots[int32(i)] = bundle(stone, dirt)
				movingBorderReply(t, a.command(fmt.Sprintf(`item replace block 1 -60 0 container.%d with minecraft:bundle[bundle_contents=[{id:"minecraft:stone",count:4},{id:"minecraft:dirt",count:3}]]`, i)), "commands.item.block.set.success")
			}
			av := openBundleChest(a, slots)
			quiet := func(m *entityReachProbe) {
				m.query(m.client.EntityID, func(p conformance.Packet) {
					switch p.ID {
					case server.IDPlayContainerSlot, server.IDPlaySetCursorItem, server.IDPlayContainerContent, server.IDPlayContainerClose:
						t.Errorf("unexpected menu packet %#x %x", p.ID, p.Data)
					}
				})
			}
			selectSecond := func(m *entityReachProbe, slot int32) {
				var pkt protocol.Buffer
				pkt.VarInt(slot)
				pkt.VarInt(1)
				sendChatWirePacket(t, m.client, server.IDPlayBundleItemSelectedSB, pkt.Bytes())
				quiet(m)
			}
			selectSecond(a, 0)
			var closeMenu protocol.Buffer
			closeMenu.VarInt(av.window)
			sendChatWirePacket(t, a.client, server.IDPlayCloseContainerSB, closeMenu.Bytes())
			quiet(a)
			old := av.window
			av = openBundleChest(a, slots)
			if old == av.window {
				t.Fatal("chest did not reopen with a fresh window")
			}
			bv := openBundleChest(b, slots)
			extract := func(actor, other *crafterMenuViewer, slot int16, item, rest server.ItemStack) {
				t.Helper()
				t.Logf("slot %d, next entry %s", slot, stackKey(item))
				actor.sendPredictedClick(t, actor.state, slot, 1, 0, server.ItemStack{}, false, nil)
				actor.expectCursorEvents(t, []crafterCursorEvent{{slot, bundle(rest)}, {-1, item}})
				other.expectCursorEvents(t, []crafterCursorEvent{{slot, bundle(rest)}})
				if slot == 0 {
					// Both viewers see a passive write. The actor still has
					// the dirt on the cursor and must be able to reinsert it.
					if err := a.client.Command("item replace block 1 -60 0 container.8 with minecraft:iron_ingot 7"); err != nil {
						t.Fatal(err)
					}
					update := []crafterCursorEvent{{8, server.ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 7}}}
					actor.expectCursorEvents(t, update)
					other.expectCursorEvents(t, update)
				}
				actor.sendPredictedClick(t, actor.state, slot, 0, 0, server.ItemStack{}, false, nil)
				actor.expectCursorEvents(t, []crafterCursorEvent{{slot, bundle(item, rest)}})
				other.expectCursorEvents(t, []crafterCursorEvent{{slot, bundle(item, rest)}})
				quiet(a)
				quiet(b)
			}
			extract(av, bv, 0, dirt, stone)
			selectSecond(a, 1)
			quiet(b)
			extract(bv, av, 1, dirt, stone)
			selectSecond(b, 2)
			selectSecond(a, 2)
			quiet(b)
			extract(av, bv, 2, stone, dirt)
			a.expectAge(age)
		})
	}
}
