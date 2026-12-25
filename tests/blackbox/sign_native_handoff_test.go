//go:build blackbox

package blackbox

import (
	"context"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
)

// Keep the same front on all three servers. The Go leg replaces the
// reverse and removes the wax. Check live tags and both saved sides.
func TestSignStyledNativeHandoff(t *testing.T) {
	const block = `oak_hanging_sign[rotation=0,attached=true]{front_text:{messages:[{text:"Port",bold:1b,color:"red"},"Line 2","",""],filtered_messages:[{text:"Dock",italic:1b},"Line 2","",""],color:"gray",has_glowing_text:1b},back_text:{messages:["East","","",""],filtered_messages:["West","","",""]},is_waxed:1b}`
	pos := [3]int32{8, -58, 8}
	type tag = map[string]any
	want := func(changed, onDisk bool) tag {
		front := tag{
			"messages":          signListBB(tag{"text": "Port", "bold": int8(1), "color": "red"}, "Line 2"),
			"filtered_messages": signListBB(tag{"text": "Dock", "italic": int8(1)}, "Line 2"),
			"has_glowing_text":  int8(1), "color": "gray",
		}
		row := tag{"front_text": front, "back_text": plainSignSideBB("East", "West", "black", false), "is_waxed": int8(1), "components": tag{}}
		if changed {
			row["is_waxed"] = int8(0)
			row["back_text"] = tag{
				"color": "blue", "has_glowing_text": int8(0),
				"messages":          signListBB(tag{"translate": "shelf.key", "fallback": "Docks"}),
				"filtered_messages": signListBB("South"),
			}
		}
		if onDisk {
			row["id"] = "minecraft:hanging_sign"
			row["x"], row["y"], row["z"] = pos[0], pos[1], pos[2]
			row["keepPacked"] = int8(0)
		}
		return row
	}
	txn := int32(280)
	live := func(c *combatClock, changed bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		txn++
		got := readSignRecordBB(t, ctx, c.peer, pos, txn)
		if expected := want(changed, false); !reflect.DeepEqual(got, expected) {
			t.Fatalf("live sign %#v, want %#v", got, expected)
		}
	}
	saved := func(changed bool) func(string) {
		return func(dir string) {
			t.Helper()
			list, ok := readChunkAt(t, dir, 0, 0)["block_entities"].(nbt.List)
			if !ok || list.Elem != nbt.TagCompound {
				t.Fatal("no block entities")
			}
			found := 0
			for _, item := range list.Items {
				m, _ := item.(tag)
				if m["x"] != pos[0] || m["y"] != pos[1] || m["z"] != pos[2] {
					continue
				}
				found++
				if expected := want(changed, true); !reflect.DeepEqual(m, expected) {
					t.Fatalf("saved sign %#v, want %#v", m, expected)
				}
			}
			if found != 1 {
				t.Fatalf("got %d signs at %v", found, pos)
			}
		}
	}
	exchangePlayerFileBB(t, "PaintKeeper", [3]playerFilePassBB{
		{play: func(c *combatClock) {
			c.command("setblock 8 -57 8 stone strict", "commands.setblock.success")
			c.command("setblock 8 -58 8 "+block+" strict", "commands.setblock.success")
			live(c, false)
		}, saved: saved(false)},
		{play: func(c *combatClock) {
			live(c, false)
			c.command(`data merge block 8 -58 8 {back_text:{color:"blue",messages:[{translate:"shelf.key",fallback:"Docks"},"","",""],filtered_messages:["South","","",""]},is_waxed:0b}`, "commands.data.block.modified")
			live(c, true)
		}, saved: saved(true)},
		{play: func(c *combatClock) { live(c, true) }, saved: saved(true)},
	})
}
