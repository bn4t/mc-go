//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

// A correct /data reply can hide a broken region file. Exercise both
// directions, including a book carried unchanged through the Go save.
func TestLecternNativeHandoff(t *testing.T) {
	const signed = `lectern[facing=north,has_book=true]{Book:{id:"minecraft:written_book",count:1,components:{"minecraft:written_book_content":{title:"Harbor Log",author:"Scribe",pages:["Harbor notes 17","Copper lanterns"],resolved:1b}}},Page:1}`
	const draft = `lectern[has_book=true]{Book:{id:"minecraft:writable_book",count:1,components:{"minecraft:writable_book_content":{pages:["A","B","C"]}}},Page:80}`
	const blank = `lectern[has_book=true]{Book:{id:"minecraft:writable_book",count:1},Page:5}`
	const items = `lectern[has_book=true]{Items:[{id:"minecraft:writable_book",count:1,Slot:0b}]}`
	start := [...]string{signed, draft, "lectern", blank, items}
	set := func(c *combatClock, x int, block string) {
		c.command(fmt.Sprintf("setblock %d -60 8 %s", x, block), "commands.setblock.success")
	}
	want := func(x int, edited, disk bool) map[string]any {
		num := func(i int) any {
			if disk {
				return int32(i)
			}
			return float64(i)
		}
		pages := func(text ...string) any {
			var list []any
			for _, s := range text {
				list = append(list, map[string]any{"raw": s})
			}
			if disk {
				return nbt.List{Elem: nbt.TagCompound, Items: list}
			}
			return list
		}
		m := map[string]any{"id": "minecraft:lectern", "x": num(x), "y": num(-60), "z": num(8), "components": map[string]any{}}
		if disk {
			m["keepPacked"] = int8(0)
		}
		book := map[string]any{"id": "minecraft:writable_book", "count": num(1)}
		switch {
		case x == 8:
			content := map[string]any{
				"pages":  pages("Harbor notes 17", "Copper lanterns"),
				"title":  map[string]any{"raw": "Harbor Log"},
				"author": "Scribe", "resolved": float64(1),
			}
			if disk {
				content["resolved"] = int8(1)
			}
			book["id"] = "minecraft:written_book"
			book["components"] = map[string]any{"minecraft:written_book_content": content}
			m["Book"], m["Page"] = book, num(1)
		case x == 9:
			book["components"] = map[string]any{"minecraft:writable_book_content": map[string]any{"pages": pages("A", "B", "C")}}
			m["Book"], m["Page"] = book, num(2)
			if edited {
				m["Page"] = num(0)
			}
		case x == 11 && !edited:
			m["Book"], m["Page"] = book, num(-1)
		}
		return m
	}
	live := func(c *combatClock, edited bool) {
		t.Helper()
		for i := range start {
			x := 8 + i
			args := c.command(fmt.Sprintf("data get block %d -60 8", x), "commands.data.block.query")
			if len(args) != 4 {
				t.Fatalf("lectern %d reply %v", x, args)
			}
			r := snbtReader{s: mobKBComponentTextBB(args[3])}
			if got, expected := r.value(), want(x, edited, false); r.truncated || !reflect.DeepEqual(got, expected) {
				t.Fatalf("live lectern %d: %s, want %#v", x, r.s, expected)
			}
		}
	}
	saved := func(edited bool) func(string) {
		return func(dir string) {
			t.Helper()
			list, ok := readChunkAt(t, dir, 0, 0)["block_entities"].(nbt.List)
			if !ok || list.Elem != nbt.TagCompound {
				t.Fatalf("invalid block_entities in %s", dir)
			}
			found := map[int]bool{}
			for _, raw := range list.Items {
				m, _ := raw.(map[string]any)
				xx, _ := m["x"].(int32)
				x := int(xx)
				if x < 8 || x >= 8+len(start) || m["y"] != int32(-60) || m["z"] != int32(8) {
					continue
				}
				if expected := want(x, edited, true); found[x] || !reflect.DeepEqual(m, expected) {
					t.Fatalf("saved lectern %d: %#v, duplicate=%t, want %#v", x, m, found[x], expected)
				}
				found[x] = true
			}
			if len(found) != len(start) {
				t.Fatalf("incomplete lecterns in %s: %v", dir, found)
			}
		}
	}
	exchangePlayerFileBB(t, "ReadNote", [3]playerFilePassBB{
		{play: func(c *combatClock) {
			for i, block := range start {
				set(c, i+8, block)
			}
			live(c, false)
		}, saved: saved(false)},
		{play: func(c *combatClock) {
			live(c, false)
			c.command("data merge block 9 -60 8 {Page:-9}", "commands.data.block.modified")
			set(c, 10, items)
			c.command("data remove block 11 -60 8 Book", "commands.data.block.modified")
			live(c, true)
		}, saved: saved(true)},
		{play: func(c *combatClock) { live(c, true) }, saved: saved(true)},
	})
}
