//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

func TestPlayerResultCreditParity(t *testing.T) {
	var reference []string
	runEntityReach(t, "GridCredit", func(m *entityReachProbe) {
		t := m.t
		v := newPlayerCraftMover(m)
		enableInventoryClock(m)
		v.put("hotbar.0 with oak_log 8")
		v.put("hotbar.4 with oak_planks 63")
		v.put("hotbar.5 with oak_planks 60")
		c := &bookMenuCapture{m: m, window: 0, state: v.state, firstState: -1}
		var rows []string
		planks := craftMoveStack("oak_planks", 4)
		// Take with each button, merge into the cursor, retry stale, then
		// compare a stack with too little space to an exact fit.
		for i, step := range []struct {
			slot   int16
			button byte
			stale  bool
		}{
			{36, 0, false}, {1, 0, false}, {0, 1, false}, {0, 1, false}, {0, 0, false}, {37, 0, false},
			{0, 1, true}, {38, 0, false}, {40, 0, false}, {0, 1, false}, {0, 0, false}, {40, 0, false},
			{41, 0, false}, {0, 1, false}, {0, 1, false}, {41, 0, false}, {0, 0, false}, {0, 1, false},
			{42, 0, false}, {0, 2, false}, {0, 1, false}, {39, 0, false}, {0, 1, false},
		} {
			state := c.state
			if step.stale {
				state--
			}
			v.sendPredictedClick(t, state, step.slot, step.button, 0, server.ItemStack{}, false, nil)
			waitInventoryFrames(m, c.observe)
			inv := m.query(m.client.EntityID, c.observe)["Inventory"]
			var crafted int32
			for _, stat := range giveAwardStats(t, m.client, fmt.Sprint("step-", i), c.observe) {
				if stat.cat == 1 && stat.id == planks.ID {
					crafted = stat.val
				}
			}
			row := fmt.Sprintf("%v credit=%d %v | %v", step, crafted, inv, c.seen)
			if reference != nil && row != reference[i] {
				t.Fatalf("step %d got %s want %s", i, row, reference[i])
			}
			c.seen = nil
			rows = append(rows, row)
		}
		checkHiveRows(t, "result credit", rows, "23037b431bdc14cdeb64d4251952fa7f406371fffb1f38db5855cfc0f812b2a3")
		reference = rows
	})
}
