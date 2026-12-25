//go:build blackbox

package blackbox

import (
	"fmt"
	"mc-go/internal/server"
	"mc-go/internal/world"
	"slices"
	"testing"
)

// These pickups deliberately omit predictions. Check the cursor correction,
// then the forced close, the returned stack and the next inventory revision.
func TestStorageCursorReturnParity(t *testing.T) {
	withBlockMenuBB(t, nil, func(p *menuBlockProbeBB) {
		v := &stationPeerBB{combatClock: p.combatClock, source: server.ItemStack{ID: world.ItemIDs["diamond"], Count: 3}, inventory: 1}
		v.extra = append(v.extra, server.IDPlayContainerSlot, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory)
		v.observe = v.record
		for _, tc := range []struct {
			block       string
			menu, slots int
		}{
			{"barrel", 2, 27}, {"hopper", 16, 5}, {"furnace", 14, 3}, {"shulker_box", 20, 27}, {"ender_chest", 2, 27}, {"chest", 2, 27}, {"crafting_table", 12, 10}, {"anvil", 8, 3},
		} {
			check := func(step string, want ...string) {
				v.t.Helper()
				v.waitPlayerFrames("MenuTicks", 3)
				if !slices.Equal(v.events, want) {
					v.t.Fatalf("%s %s got %v want %v", tc.block, step, v.events, want)
				}
				v.events = nil
			}
			v.window++
			v.size = tc.slots
			p.set(tc.block)
			v.command("item replace entity @s inventory.0 with diamond 3", "commands.item.entity.set.success.single")
			check("seed", "inventory9=input")
			sendMenuUseBB(v.combatClock, 8, 8, 0, v.window)
			check("open", fmt.Sprintf("open%d", tc.menu), "contents", "ack")
			sendStaleCollectClick(v.t, v.peer, v.window, v.state, int16(tc.slots), 0)
			check("pick", fmt.Sprintf("slot%d=-", tc.slots), "cursor=input")
			p.move(17.99)
			check("expire", "close", "return0=input", "inventory36=input")
			v.command("clear @s diamond", "commands.clear.success.single")
			p.move(6.5)
			p.set("stone")
			check("clear", "inventory36=-", "inventory0=-")
		}
	})
}
