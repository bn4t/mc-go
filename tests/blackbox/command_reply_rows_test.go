//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

// A missing source can suppress a continuation without any System Chat.
// Keep the owner receipt inside capture for those commands too.
func checkPlayerCommandRows(t *testing.T, prefix string, count int, digest string, setup func(*combatClock) []string) {
	t.Helper()
	var reference []string
	runHiveClock(t, "AnySlot", func(d *combatClock) {
		t := d.t
		before := d.now()
		inputs := setup(d)
		if len(inputs) != count {
			t.Fatalf("got %d commands want %d", len(inputs), count)
		}
		var rows []string
		for _, input := range inputs {
			cmd := prefix + input
			var replies []string
			for _, f := range d.capture(cmd) {
				if f.ID != server.IDPlaySystemChatCB {
					continue
				}
				tree, ok := componentTree(fmt.Sprintf("%#x:%s", f.ID, f.Data), true)
				if !ok {
					t.Fatalf("%s undecoded %x", cmd, f.Data)
				}
				replies = append(replies, tree)
			}
			row := fmt.Sprintf("%s | %v", input, replies)
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
		}
		checkHiveRows(t, t.Name(), rows, digest)
		reference = rows
		if d.now() != before {
			t.Fatal("time moved")
		}
	})
}
