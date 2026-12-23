//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/internal/server"
)

func TestPlayerDragWireParity(t *testing.T) {
	runEntityReach(t, "DragPredict", func(m *entityReachProbe) {
		v := newPlayerCraftMover(m)
		type event = crafterCursorEvent
		empty := server.ItemStack{}
		pumpkin := func(n int32) server.ItemStack { return craftMoveStack("carved_pumpkin", n) }
		click := playerPickupClicks(m, v.crafterMenuViewer)
		drag := func(slot int16, key byte, cursor server.ItemStack, predictions []event, want ...event) {
			m.t.Helper()
			v.sendPredictedClick(m.t, v.state, slot, key, 5, cursor, false, predictions)
			v.checkPlayerPickup(m, slot, empty, nil, want...)
		}

		// The stock client selected one hotbar slot by dragging the
		// pumpkin from its offhand. All three predictions were correct.
		v.put("hotbar.0 with carved_pumpkin 2")
		v.put("weapon.offhand with carved_pumpkin")
		click(45, 0, pumpkin(1), []event{{45, empty}})
		drag(-999, 0, pumpkin(1), nil)
		drag(36, 1, pumpkin(1), nil)
		drag(-999, 2, empty, []event{{36, pumpkin(3)}})
		click(36, 0, empty, nil, event{36, empty}, event{-1, pumpkin(3)})

		// Wrong cursors are corrected at start and selection. Ending
		// the drag reports both slots first and the remainder last.
		drag(-999, 0, empty, nil, event{-1, pumpkin(3)})
		drag(5, 1, empty, nil, event{-1, pumpkin(3)})
		drag(45, 1, empty, nil, event{-1, pumpkin(3)})
		drag(-999, 2, empty, nil, event{5, pumpkin(1)}, event{45, pumpkin(1)}, event{-1, pumpkin(1)})
		click(36, 0, empty, []event{{36, pumpkin(1)}})

		plank := func(n int32) server.ItemStack { return craftMoveStack("oak_planks", n) }
		button := craftMoveStack("oak_button", 1)
		sticks := craftMoveStack("stick", 4)
		slots := map[int32]server.ItemStack{0: sticks, 1: plank(3), 3: plank(3), 5: pumpkin(1), 36: pumpkin(1), 45: pumpkin(1)}
		v.put("hotbar.1 with oak_planks 6")
		click(37, 0, plank(6), []event{{37, empty}})
		drag(-999, 0, plank(6), nil)
		drag(1, 1, plank(6), nil)
		drag(3, 1, plank(6), nil)
		drag(-999, 2, empty, nil, event{0, button}, event{0, sticks}, event{1, plank(3)}, event{3, plank(3)})
		v.stalePlayerPickup(m.t, 9, empty, slots)

		// A stale end restores the same cells. Both previews still
		// arrive before the snapshot replaces per-slot corrections.
		click(1, 0, plank(3), []event{{1, empty}}, event{0, button}, event{0, button})
		click(37, 0, empty, []event{{37, plank(3)}})
		click(3, 0, plank(3), []event{{3, empty}}, event{0, empty}, event{0, empty})
		click(37, 0, empty, []event{{37, plank(6)}})
		click(37, 0, plank(6), []event{{37, empty}})
		drag(-999, 0, plank(6), nil)
		drag(1, 1, plank(6), nil)
		drag(3, 1, plank(6), nil)
		v.sendPredictedClick(m.t, -1, -999, 2, 5, empty, false, nil)
		v.checkPlayerPickup(m, -999, empty, slots, event{0, button}, event{0, sticks})
	})
}
