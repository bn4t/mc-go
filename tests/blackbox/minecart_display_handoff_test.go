//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/world"
)

// Keep the first six records through an official to Go edit. Add six
// more on the Go leg to exercise creation in both directions.
func TestMinecartDisplayNativeHandoff(t *testing.T) {
	type display struct {
		kind, state, axis string
		offset            int32
		stored            bool
	}
	rows := []display{
		{"minecart", "oak_log", "x", -30, true},
		{"chest_minecart", "air", "", 6, true},
		{"hopper_minecart", "gold_block", "", 1, false},
		{"furnace_minecart", "gravel", "", 6, false},
		{"tnt_minecart", "stone", "", 0, true},
		{"command_block_minecart", "oak_log", "y", 2000, true},
	}
	tag := func(i int) string { return fmt.Sprintf("Show%d", i) }
	target := func(i int) string { return "@e[tag=" + tag(i) + ",limit=1]" }
	add := func(d *combatClock, start int) {
		t.Helper()
		for j, r := range rows {
			i := j + start
			fields := ""
			if r.axis != "" {
				fields = ",Properties:{axis:" + r.axis + "}"
			}
			command := ""
			if r.kind == "command_block_minecart" {
				command = `,Command:"say kept"`
			}
			d.command(fmt.Sprintf("summon %s %d -58 %d {Tags:[%s],UUID:[I;82,13,46,%d],NoGravity:1b,DisplayState:{Name:%s%s},DisplayOffset:%d%s}", r.kind, 3+(i%4)*3, 3+(i/4)*4, tag(i), i, r.state, fields, r.offset, command), "commands.summon.success")
		}
	}
	expected := func(i int, edited bool) display {
		r := rows[i%len(rows)]
		if edited {
			switch i {
			case 0:
				r.axis = "z"
				r.offset = 18
			case 1:
				r.state = ""
				r.stored = false
			case 2:
				r.offset = -12
				r.stored = true
			case 5:
				r.state = "air"
				r.axis = ""
			}
		}
		return r
	}
	live := func(d *combatClock, n int, edited bool) {
		t.Helper()
		for i := range n {
			r := expected(i, edited)
			get := "data get entity " + target(i) + " "
			relData(t, d, get+"UUID", fmt.Sprintf("[I;82,13,46,%d]", i))
			if r.state != "" {
				relData(t, d, get+"DisplayState.Name", fmt.Sprintf("%q", "minecraft:"+r.state))
				if r.axis != "" {
					relData(t, d, get+"DisplayState.Properties.axis", fmt.Sprintf("%q", r.axis))
				}
			} else {
				relReplies(t, d, get+"DisplayState", "arguments.nbtpath.nothing_found")
			}
			if r.stored {
				relData(t, d, get+"DisplayOffset", fmt.Sprint(r.offset))
			} else {
				relReplies(t, d, get+"DisplayOffset", "arguments.nbtpath.nothing_found")
			}
			if r.kind == "command_block_minecart" {
				relData(t, d, get+"Command", `"say kept"`)
			}
		}
	}
	saved := func(pass, n int, path string) {
		t.Helper()
		cols, err := world.LoadEntityRegionChunks(world.DimensionDir(path, "minecraft:overworld"))
		if err != nil {
			t.Fatal(err)
		}
		for i := range n {
			r := expected(i, pass > 0)
			uid := []int32{82, 13, 46, int32(i)}
			count := 0
			for pos, records := range cols {
				for _, m := range records {
					if !reflect.DeepEqual(m["UUID"], uid) {
						continue
					}
					count++
					if pos != ([2]int32{}) || m["id"] != "minecraft:"+r.kind {
						t.Fatalf("pass %d index %d in %v %v", pass, i, pos, m["id"])
					}
					var want any
					if r.state != "" {
						block := map[string]any{"Name": "minecraft:" + r.state}
						if r.axis != "" {
							block["Properties"] = map[string]any{"axis": r.axis}
						}
						want = block
					}
					if !reflect.DeepEqual(m["DisplayState"], want) {
						t.Fatalf("pass %d index %d display %v want %v", pass, i, m["DisplayState"], want)
					}
					value, ok := m["DisplayOffset"]
					if ok != r.stored || ok && value != r.offset {
						t.Fatalf("pass %d index %d offset %v want %d present %v", pass, i, value, r.offset, r.stored)
					}
					if r.kind == "command_block_minecart" && m["Command"] != "say kept" {
						t.Fatalf("pass %d cart %d command %v", pass, i, m["Command"])
					}
				}
			}
			if count != 1 {
				t.Fatalf("pass %d index %d found %d", pass, i, count)
			}
		}
	}
	pass := func(i int) playerFilePassBB {
		n := len(rows)
		if i > 0 {
			n *= 2
		}
		return playerFilePassBB{play: func(d *combatClock) {
			switch i {
			case 0:
				d.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
				d.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
				add(d, 0)
			case 1:
				live(d, len(rows), false)
				d.command("data merge entity "+target(0)+" {DisplayState:{Properties:{axis:z}},DisplayOffset:18}", "commands.data.entity.modified")
				d.command("data remove entity "+target(1)+" DisplayState", "commands.data.entity.modified")
				d.command("data remove entity "+target(1)+" DisplayOffset", "commands.data.entity.modified")
				d.command("data merge entity "+target(2)+" {DisplayOffset:-12}", "commands.data.entity.modified")
				d.command("data modify entity "+target(5)+" DisplayState set value {Name:air}", "commands.data.entity.modified")
				add(d, len(rows))
			}
			live(d, n, i > 0)
		}, saved: func(path string) { saved(i, n, path) }}
	}
	exchangePlayerFileBB(t, "DisplayKeeper", [3]playerFilePassBB{pass(0), pass(1), pass(2)})
}
