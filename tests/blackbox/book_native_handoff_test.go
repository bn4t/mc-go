//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestBookEditsNativeHandoff(t *testing.T) {
	const name = "PageKeeper"
	const plain = "writable_book"
	const absent = "writable_book[!writable_book_content]"
	type book struct {
		removed     bool
		page, title string
	}
	type shelf [3]book
	empty := book{}
	disabled := book{removed: true}
	first := shelf{disabled, empty, {page: "draft 😀"}}
	second := shelf{{page: "new draft"}, {page: "final text", title: "autumn"}, disabled}
	third := second
	third[0] = book{page: "finished", title: "winter"}

	// Check the complete Inventory list. Disk counts and slots keep their
	// native Int and Byte tags. The in-game query uses the SNBT reader.
	want := func(state shelf, disk bool) []any {
		var items []any
		for i, b := range state {
			st := map[string]any{"id": "minecraft:writable_book", "count": float64(1), "Slot": float64(i)}
			if disk {
				st["count"] = int32(1)
				st["Slot"] = int8(i)
			}
			comps := map[string]any{}
			if b.removed {
				comps["!minecraft:writable_book_content"] = map[string]any{}
			}
			if b.page != "" {
				pages := []any{map[string]any{"raw": b.page}}
				content := map[string]any{"pages": pages}
				if disk {
					content["pages"] = nbt.List{Elem: nbt.TagCompound, Items: pages}
				}
				if b.title != "" {
					st["id"] = "minecraft:written_book"
					content["author"] = name
					content["title"] = map[string]any{"raw": b.title}
					content["resolved"] = float64(1)
					if disk {
						content["resolved"] = int8(1)
					}
					comps["minecraft:written_book_content"] = content
				} else {
					comps["minecraft:writable_book_content"] = content
				}
			}
			if len(comps) > 0 {
				st["components"] = comps
			}
			items = append(items, st)
		}
		return items
	}
	saved := func(state shelf) func(string) {
		return func(world string) {
			t.Helper()
			inv, ok := readPlayerSaveNBT(t, world, name)["Inventory"].(nbt.List)
			if !ok || inv.Elem != nbt.TagCompound || !reflect.DeepEqual(inv.Items, want(state, true)) {
				t.Fatalf("saved in %s: %#v, want %#v", world, inv, want(state, true))
			}
		}
	}
	live := func(c *combatClock, state shelf) {
		t.Helper()
		args := c.command("data get entity @s Inventory", "commands.data.entity.query")
		if len(args) != 2 {
			t.Fatalf("query %v", args)
		}
		r := snbtReader{s: mobKBComponentTextBB(args[1])}
		if result := r.value(); r.truncated || !reflect.DeepEqual(result, want(state, false)) {
			t.Fatalf("live inventory %s, want %#v", r.s, want(state, false))
		}
	}
	slot := func(c *combatClock, i int, item string) {
		c.command(fmt.Sprintf("item replace entity @s hotbar.%d with %s", i, item), "commands.item.entity.set.success.single")
	}
	edit := func(c *combatClock, i int32, b book) {
		var body protocol.Buffer
		body.VarInt(i)
		body.VarInt(1)
		body.String(b.page)
		body.Bool(b.title != "")
		if b.title != "" {
			body.String(b.title)
		}
		sendChatWirePacket(t, c.peer, server.IDPlayEditBookSB, body.Bytes())
		c.waitPlayerFrames("Pages", 3)
	}
	exchangePlayerFileBB(t, name, [3]playerFilePassBB{
		{play: func(c *combatClock) {
			c.command("scoreboard objectives add Pages minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			// The add receipt can precede the first play_time score.
			// Cross a tick before reading it, then keep the world frozen.
			c.advance(1)
			c.waitPlayerFrames("Pages", 2)
			slot(c, 0, absent)
			slot(c, 1, plain)
			slot(c, 2, plain)
			edit(c, 2, first[2])
			live(c, first)
		}, saved: saved(first)},
		{play: func(c *combatClock) {
			live(c, first)
			edit(c, 0, second[1])
			live(c, first)
			slot(c, 0, plain)
			edit(c, 0, second[0])
			edit(c, 1, second[1])
			slot(c, 2, absent)
			live(c, second)
		}, saved: saved(second)},
		{play: func(c *combatClock) {
			live(c, second)
			edit(c, 1, third[0])
			edit(c, 2, third[0])
			live(c, second)
			edit(c, 0, third[0])
			live(c, third)
		}, saved: saved(third)},
	})
}
