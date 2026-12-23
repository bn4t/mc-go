//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCarriedBundleInventoryWireParity(t *testing.T) {
	runEntityReach(t, "CarryInv", func(m *entityReachProbe) { checkCarriedBundle(m, false) })
}

func TestCarriedBundleChestWireParity(t *testing.T) {
	runEntityReach(t, "CarryChest", func(m *entityReachProbe) { checkCarriedBundle(m, true) })
}

// The cursor holds the bundle. A correct plain prediction for the
// destination suppresses its slot packet, independently of the cursor.
func checkCarriedBundle(m *entityReachProbe, chest bool) {
	t := m.t
	stone := server.ItemStack{ID: world.ItemIDs["stone"], Count: 4}
	empty := server.ItemStack{}
	bare := expectedBundleStack(t, "bundle")
	filled := expectedBundleStack(t, "bundle", stone)
	const item = `minecraft:bundle[bundle_contents=[{id:"minecraft:stone",count:4}]]`
	v := &crafterMenuViewer{peer: m.client}
	slots := map[int32]server.ItemStack{}
	size, slot := int32(46), int16(38)
	if chest {
		size, slot = 63, 1
		movingBorderReply(t, m.command("setblock 1 -60 0 chest"), "commands.setblock.success")
		movingBorderReply(t, m.command("item replace block 1 -60 0 container.0 with "+item), "commands.item.block.set.success")
		slots[0] = filled
		v = openBundleChest(m, slots)
		delete(slots, 0)
		v.sendPredictedClick(t, -1, 0, 0, 0, empty, false, nil)
		checkBundleReply(m, v, size, slots, "pickup", filled, "full")
	} else {
		movingBorderReply(t, m.command("item replace entity @s hotbar.1 with "+item), "commands.item.entity.set.success.single")
		v.stalePlayerPickup(t, 37, filled, slots)
	}
	changed := fmt.Sprintf("slot%d", slot)
	click := func(label string, button byte, predictSlot bool, predictCursor server.ItemStack, stale bool, want ...string) {
		t.Helper()
		cursor, value := filled, empty
		if button == 1 {
			cursor, value = bare, stone
		}
		state := v.state
		if stale {
			state = (state - 1) & 32767
			want = []string{"full"}
		}
		var predictions []crafterCursorEvent
		if predictSlot {
			predictions = []crafterCursorEvent{{slot, value}}
		}
		v.sendPredictedClick(t, state, slot, button, 0, predictCursor, false, predictions)
		slots[int32(slot)] = value
		if !chest {
			want = append([]string{"slot0"}, want...)
		}
		checkBundleReply(m, v, size, slots, label, cursor, want...)
	}
	click("extract", 1, false, empty, false, changed, "cursor")
	click("absorb predicted slot", 0, true, empty, false, "cursor")
	click("predict both", 1, true, bare, false)
	click("absorb", 0, false, empty, false, changed, "cursor")
	click("predict cursor", 1, false, bare, false, changed)
	click("stale absorb", 0, true, empty, true)
	click("stale extract", 1, true, bare, true)
}
