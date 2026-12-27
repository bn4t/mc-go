//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"strings"
	"testing"
	"time"
)

func TestFillBlockDataParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, stop := context.WithTimeout(t.Context(), 6*time.Minute)
		defer stop()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: p}
		awaitSleepColumn(t, p, 0, 0)
		cmd := func(c, key string) { t.Helper(); movingBorderReply(t, d.command(c), key) }
		cmd("tick freeze", "commands.tick.status.frozen")
		age := d.age()
		cmd("gamerule spawn_mobs false", "commands.gamerule.set")
		cmd("tp @s 7.5 132 0.5 0 0", "commands.teleport.success.location.single")
		cmd("fill 0 131 0 15 131 15 stone", "commands.fill.success")
		// Preserve spaces inside names and commands. The formatted list and
		// compound values here have no quoted spaces.
		check := func(c, want string) {
			t.Helper()
			for _, q := range d.command(c) {
				if q.ID != server.IDPlaySystemChatCB {
					continue
				}
				key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", q.ID, q.Data))
				if !ok {
					continue
				}
				got := key
				switch key {
				case "commands.fill.success":
					if len(args) != 1 {
						t.Fatalf("%s count %#v", c, args)
					}
					value := args[0]
					if m, ok := value.(map[string]any); ok {
						value = m[""]
					}
					got = fmt.Sprint(value)
				case "commands.data.block.query":
					if len(args) != 4 {
						t.Fatalf("%s data %#v", c, args)
					}
					got = playerRotationTextBB(args[3])
					if strings.HasPrefix(got, "[") || strings.HasPrefix(got, "{") {
						got = strings.ReplaceAll(got, " ", "")
					}
				case "arguments.nbtpath.nothing_found":
					if len(args) != 1 {
						t.Fatalf("%s missing path %#v", c, args)
					}
					got += "=" + playerRotationTextBB(args[0])
				}
				if got != want {
					t.Fatalf("%s got %q want %q", c, got, want)
				}
				return
			}
			t.Fatalf("%s missing command feedback", c)
		}
		const noChange = "commands.fill.failed"
		for i, v := range []struct{ name, field, tag0, tag1, initial, changed, empty string }{
			{"sculk_sensor", "last_vibration_frequency", "{last_vibration_frequency:7}", "{last_vibration_frequency:-1}",
				`7`, `-1`, `0`},
			{"calibrated_sculk_sensor[facing=west]", "last_vibration_frequency", "{last_vibration_frequency:9}", "{last_vibration_frequency:13}",
				`9`, `13`, `0`},
			{"comparator[facing=west]", "OutputSignal", "{OutputSignal:8}", "{OutputSignal:11}",
				`8`, `11`, `0`},
			{"hopper", "TransferCooldown", "{TransferCooldown:9}", "{TransferCooldown:11}",
				`9`, `11`, `-1`},
			{"furnace", "cooking_total_time", "{cooking_total_time:40}", "{cooking_total_time:71}",
				`40s`, `71s`, `0s`},
			{"barrel", "Items", `{Items:[{Slot:0b,id:"minecraft:apple",count:2}]}`, `{Items:[{Slot:0b,id:"minecraft:emerald",count:3}]}`,
				`[{count:2,Slot:0b,id:"minecraft:apple"}]`, `[{count:3,Slot:0b,id:"minecraft:emerald"}]`, `[]`},
			{"chest", "CustomName", `{CustomName:"A"}`, `{CustomName:"B"}`,
				`"A"`, `"B"`, `arguments.nbtpath.nothing_found=CustomName`},
			{"command_block", "Command", `{Command:"say A"}`, `{Command:"say B"}`,
				`"say A"`, `"say B"`, `""`},
			{"oak_sign", "is_waxed", "{is_waxed:1b}", "{is_waxed:0b}",
				`1b`, `0b`, `0b`},
			{"stone", "Items", "{foo:1}", "{foo:2}",
				`commands.data.block.invalid`, `commands.data.block.invalid`, `commands.data.block.invalid`},
			{"lectern", "Page", `{Page:1}`, `{Page:0}`,
				`arguments.nbtpath.nothing_found=Page`, `arguments.nbtpath.nothing_found=Page`, `arguments.nbtpath.nothing_found=Page`},
			{"test_block", "message", `{message:"abc"}`, `{message:"xyz"}`,
				`"abc"`, `"xyz"`, `""`},
		} {
			z := i + 1
			fill := func(input, mode, count, want string) {
				t.Helper()
				check(fmt.Sprintf("fill 2 132 %d 4 132 %d %s%s%s", z, z, v.name, input, mode), count)
				check(fmt.Sprintf("data get block 2 132 %d %s", z, v.field), want)
			}
			// Neither an ordinary solid nor a lectern without a book
			// retains the supplied field.
			change := "3"
			if v.name == "stone" || v.name == "lectern" {
				change = noChange
			}
			fill(v.tag0, " strict", "3", v.initial)
			fill(v.tag0, " strict", noChange, v.initial)
			fill(v.tag1, " strict", change, v.changed)
			fill("", "", noChange, v.changed)
			fill(v.tag0, "", change, v.initial)
			fill("{}", "", change, v.empty)
		}
		for _, c := range []struct{ cmd, want string }{
			{`fill 6 132 2 10 132 2 sculk_sensor{last_vibration_frequency:4,x:2,y:1,z:2,id:"minecraft:chest"} strict`, `5`},
			{`data get block 7 132 2`, `{components:{},last_vibration_frequency:4,listener:{selector:{tick:-1L},event_delay:0},x:7,y:132,z:2,id:"minecraft:sculk_sensor"}`},
			{`fill 6 132 2 10 132 2 sculk_sensor{last_vibration_frequency:6} keep`, noChange},
			{`setblock 8 132 2 sculk_sensor{last_vibration_frequency:5} strict`, `commands.setblock.success`},
			{`fill 6 132 2 10 132 2 sculk_sensor{last_vibration_frequency:5} replace sculk_sensor{last_vibration_frequency:4} strict`, `4`},
			{`fill 6 132 2 10 132 2 sculk_sensor{last_vibration_frequency:4} replace sculk_sensor{last_vibration_frequency:4}`, noChange},
			{`fill 6 132 2 10 132 2 sculk_sensor{last_vibration_frequency:5} strict`, noChange},
			{`fill 6 132 2 10 132 2 sculk_sensor{} strict`, `5`},
			{`fill 6 132 2 10 132 2 sculk_sensor{last_vibration_frequency:8} destroy`, `5`},
			{`fill 6 132 3 8 134 5 barrel{CustomName:"Two Words"} outline`, `26`},
			{`data get block 7 133 4 CustomName`, `commands.data.block.invalid`},
			{`data get block 7 132 4 CustomName`, `"Two Words"`},
			{`fill 6 132 3 8 134 5 barrel{CustomName:"Core"} keep`, `1`},
			{`data get block 7 133 4 CustomName`, `"Core"`},
			{`fill 6 132 3 8 134 5 barrel{CustomName:"Two Words"} hollow`, `1`},
			{`data get block 7 133 4 CustomName`, `commands.data.block.invalid`},
			{`fill 6 132 3 8 134 5 barrel{CustomName:"Two Words"} hollow`, noChange},
			{`fill 6 132 3 8 134 5 barrel{CustomName:"Two Words"} replace barrel{CustomName:"Two Words"} strict`, noChange},
			{`fill 6 132 8 8 132 8 barrel{CustomName:"A",Items:[{Slot:0b,id:"minecraft:coal",count:5}]} strict`, `3`},
			{`fill 6 132 8 8 132 8 barrel{Items:[{Slot:3b,id:"minecraft:carrot",count:2}]} strict`, `3`},
			{`data get block 6 132 8 Items`, `[{count:2,Slot:3b,id:"minecraft:carrot"}]`},
			{`data get block 7 132 8 CustomName`, `arguments.nbtpath.nothing_found=CustomName`},
			{`fill 10 132 8 12 132 8 oak_log[axis=bad]`, `argument.block.property.invalid`},
			{`fill 10 132 8 12 132 8 oak_log[axis=z,axis=x]`, `argument.block.property.duplicate`},
			{`fill 10 132 8 12 132 8 barrel[bad=x]`, `argument.block.property.unknown`},
			{`fill 10 132 8 12 132 8 #wool`, `argument.block.tag.disallowed`},
			{`fill 10 132 8 12 132 8 barrel{foo:}`, `snbt.parser.expected_unquoted_string`},
			{`fill 10 132 8 12 132 8 barrel{} strict extra`, `command.unknown.argument`},
			{`fill 10 132 8 12 132 8 barrel{} replace air strict extra`, `command.unknown.argument`},
			{`fill 10 132 8 12 132 8 barrel{} keep strict`, `command.unknown.argument`},
			{`fill 10 132 8 12 132 8 barrel{Items:[]} replace air strict`, `3`},
			{`fill 10 132 8 12 132 8 barrel{Items:[]} replace barrel strict`, noChange},
			{`fill 10 132 9 12 132 9 comparator[facing=west]{OutputSignal:6} strict`, `3`},
			{`fill 10 132 9 12 132 9 comparator[facing=south] strict`, `3`},
			{`data get block 11 132 9 OutputSignal`, `6`},
			{`fill 10 132 10 12 132 10 comparator[facing=west]{OutputSignal:6} strict`, `3`},
			{`fill 10 132 10 12 132 10 comparator[facing=south]{} strict`, `3`},
			{`data get block 11 132 10 OutputSignal`, `0`},
		} {
			check(c.cmd, c.want)
		}
		// Clear the middle inventory. Preserve the surrounding cells on disk.
		check("setblock 7 132 8 barrel{} strict", "commands.setblock.success")
		check("setblock 7 132 8 barrel{} strict", "commands.setblock.failed")
		check("data get block 7 132 8 Items", "[]")
		check("fill 6 132 2 10 132 2 sculk_sensor{last_vibration_frequency:31,id:\"minecraft:chest\",x:2,y:1,z:2} strict", "5")
		d.expectAge(age)
		if save == nil {
			cmd("save-all flush", "commands.save.success")
		} else if err := save(); err != nil {
			t.Fatal(err)
		}
		saved := savedBlockEntities(readChunkAt(t, dir, 0, 0))
		for x := 6; x <= 10; x++ {
			be := saved[[3]int{x, 132, 2}]
			if be["id"] != "minecraft:sculk_sensor" || be["last_vibration_frequency"] != int32(31) {
				t.Errorf("sensor x=%d %#v", x, be)
			}
		}
		if wrong := saved[[3]int{2, 1, 2}]; wrong != nil {
			t.Errorf("redirected data %#v", wrong)
		}
		for x := 6; x <= 8; x++ {
			be := saved[[3]int{x, 132, 8}]
			items, ok := be["Items"].(nbt.List)
			if be["id"] != "minecraft:barrel" || be["CustomName"] != nil || !ok {
				t.Fatalf("barrel x=%d %#v", x, be)
			}
			if x == 7 {
				if len(items.Items) != 0 {
					t.Errorf("center retained inventory %#v", be)
				}
				continue
			}
			if len(items.Items) != 1 {
				t.Fatalf("wrong inventory x=%d %#v", x, items)
			}
			it, ok := items.Items[0].(map[string]any)
			if !ok || it["id"] != "minecraft:carrot" || it["Slot"] != int8(3) || it["count"] != int32(2) {
				t.Errorf("barrel x=%d stack %#v", x, it)
			}
		}
		d.expectAge(age)
	})
}
