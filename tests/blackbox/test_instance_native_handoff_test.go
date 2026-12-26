//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// Keep one component unchanged through the middle save. Change the
// other two records with actual editor packets on the Go server.
func TestInstanceMessageNativeHandoff(t *testing.T) {
	rows := []struct{ wire, stored any }{
		{nbt.List{Elem: nbt.TagString, Items: []any{"one", "two", "three"}}, map[string]any{"text": "one", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"two", "three"}}}},
		{map[string]any{"text": "blue", "color": "#aabbcc", "unknown": "drop"}, map[string]any{"text": "blue", "color": "#AABBCC"}},
		{map[string]any{"translate": "demo.key", "with": nbt.List{Elem: nbt.TagString, Items: []any{"one", "名"}}}, map[string]any{"translate": "demo.key", "with": nbt.List{Elem: nbt.TagString, Items: []any{"one", "名"}}}},
		{map[string]any{"text": "after", "italic": int32(2), "font": "default"}, map[string]any{"text": "after", "italic": int8(1), "font": "minecraft:default"}},
	}
	packet := func(i int, edited, stored bool) instancePacket {
		idx := i
		if edited && i == 1 {
			idx = 3
		}
		msg := rows[idx].wire
		if stored {
			msg = rows[idx].stored
		}
		x := instancePacket{action: 2, present: 1, name: "demo:room", size: [3]int32{1, 2, 3}, rotation: int32(i), ignore: 1, status: 2, hasMessage: 1, message: msg}
		if edited && i == 2 {
			x.hasMessage = 0
			x.message = nil
			x.rotation = 3
			x.status = 0
		}
		return x
	}
	var snapshots [3]int
	stage := func(pass int) playerFilePassBB {
		live := func(c *combatClock) {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			m := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c.peer}}
			noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode=creative]")
			for i := 0; i < 3; i++ {
				pos := [3]int32{int32(8 + i), -60, 10}
				if pass == 0 {
					c.command(fmt.Sprintf("setblock %d -60 10 test_instance_block", pos[0]), "commands.setblock.success")
				}
				check := func(edited bool) {
					t.Helper()
					tag := editorBlockTag(m, pos, nil)
					want := map[string]any{"components": map[string]any{}, "data": packet(i, edited, true).record()}
					if !reflect.DeepEqual(tag, want) {
						t.Fatalf("pass %d live %d got %#v want %#v", pass, i, tag, want)
					}
				}
				if pass > 0 {
					check(pass == 2)
				}
				if pass == 0 || pass == 1 && i > 0 {
					x := packet(i, pass == 1, false)
					sendChatWirePacket(t, c.peer, server.IDPlayTestInstanceBlockActionSB, x.encode(t, pos))
					check(pass == 1)
				}
			}
		}
		saved := func(root string) {
			t.Helper()
			list, ok := readChunkAt(t, root, 0, 0)["block_entities"].(nbt.List)
			if !ok || list.Elem != nbt.TagCompound {
				t.Fatal("missing block entities")
			}
			var seen [3]bool
			for _, entry := range list.Items {
				tag, _ := entry.(map[string]any)
				x, _ := tag["x"].(int32)
				if x < 8 || x > 10 || tag["y"] != int32(-60) || tag["z"] != int32(10) {
					continue
				}
				i := int(x - 8)
				want := map[string]any{"id": "minecraft:test_instance_block", "x": x, "y": int32(-60), "z": int32(10), "keepPacked": int8(0), "components": map[string]any{}, "data": packet(i, pass > 0, true).record()}
				if seen[i] || !reflect.DeepEqual(tag, want) {
					t.Fatalf("pass %d saved %d got %#v, duplicate %t, want %#v", pass, i, tag, seen[i], want)
				}
				seen[i] = true
			}
			if seen != [3]bool{true, true, true} {
				t.Fatalf("pass %d incomplete %v", pass, seen)
			}
			snapshots[pass]++
		}
		return playerFilePassBB{play: live, saved: saved}
	}
	exchangePlayerFileBB(t, "InstKeeper", [3]playerFilePassBB{stage(0), stage(1), stage(2)})
	if snapshots != [3]int{1, 2, 1} {
		t.Fatalf("save checks %v", snapshots)
	}
}
