//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestBookPatchDuplicateParity(t *testing.T) {
	runEntityReach(t, "PenErrors", func(m *entityReachProbe) {
		t := m.t
		const cmd = "item replace entity @s weapon.mainhand with "
		movingBorderReply(t, m.command(cmd+"stone 3"), "commands.item.entity.set.success.single")
		for _, patch := range []string{
			"!writable_book_content,!writable_book_content",
			"!minecraft:writable_book_content,writable_book_content={pages:[]}",
			"writable_book_content={pages:[]},!minecraft:writable_book_content",
			"writable_book_content={pages:[]},minecraft:writable_book_content={pages:[]}",
		} {
			replies := m.command(cmd + "writable_book[" + patch + "]")
			// A duplicate is reported once, without a separate cursor.
			args := movingBorderReply(t, replies, "arguments.item.component.repeated")
			if !reflect.DeepEqual(args, []any{"minecraft:writable_book_content"}) {
				t.Errorf("duplicate %q got %v", patch, args)
			}
			count := 0
			for _, p := range replies {
				if p.ID != server.IDPlaySystemChatCB {
					continue
				}
				if _, ok := componentTree(fmt.Sprintf("%#x:%s", p.ID, p.Data), true); ok {
					count++
				}
			}
			if count != 1 {
				t.Errorf("duplicate %s returned %d command replies", patch, count)
			}
			got := readCreativeDropInventory(t, m.query(m.client.EntityID, func(conformance.Packet) {}))
			if len(got) != 1 || got[0] != (noteUseStack{Item: "minecraft:stone", Count: 3}) {
				t.Fatalf("changed inventory %v", got)
			}
		}
	})
}
