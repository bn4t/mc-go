//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestFurnaceTickViewersParity(t *testing.T) {
	const first, second = "OvenNorth", "OvenSouth"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(first, second)}, nil)
	defer targets.cleanup()

	var reference []string
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			enter := func(name string) *entityReachProbe {
				client := compactSaveOpen(t, ctx, host.addr, 776, name)
				return &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: client}}
			}
			a := enter(first)
			placeNoteUsePlayer(t, ctx, a.client, [3]float64{0.5, -60, 0.5})
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")

			prepareBookMenu(a)
			b := enter(second)
			b.command("gamemode survival @s")
			placeNoteUsePlayer(t, ctx, b.client, [3]float64{9.5, 162, 8.5})
			enableInventoryClock(a)
			a.command("clear @s")
			b.command("clear @s")

			const initial = `furnace{cooking_time_spent:0s,cooking_total_time:3s,Items:[{Slot:0b,id:"minecraft:wet_sponge",count:2},{Slot:1b,id:"minecraft:lava_bucket",count:1}]}`
			movingBorderReply(t, a.command("setblock 7 162 8 "+initial), "commands.setblock.success")
			var rows []string
			left := openBookMenu(a, 2677)
			var right *bookMenuCapture
			snap := func(label string) {
				t.Helper()
				waitInventoryFrames(a, left.observe)
				var other []string
				if right != nil {
					waitInventoryFrames(b, right.observe)
					other = right.seen
					right.seen = nil
				}
				tag := editorBlockTag(a, [3]int32{7, 162, 8}, left.observe)
				row := fmt.Sprintf("%s %v %v %v %v %v %v | %v | %v", label,
					tag["lit_time_remaining"], tag["lit_total_time"], tag["cooking_time_spent"], tag["cooking_total_time"], tag["Items"], tag["RecipesUsed"], left.seen, other)
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
				}
				rows = append(rows, row)
				left.seen = nil
			}
			step := func() { stepColdAllayHeld(t, a.movingBorderDriver, 1, left.observe) }
			snap("first")
			step()
			snap("ignite")
			right = openBookMenu(b, 2678)
			snap("late")
			step()
			snap("normal")
			step()
			snap("finish")
			snap("idle")
			left.close()
			left = openBookMenu(a, 2679)
			snap("reopen")
			step()
			snap("next")
			right.close()
			left.close()
			checkHiveRows(t, "shared furnace", rows, "6016d2aaa8bda1db1404448c60c6132144788f8049de46f573af9d63c5af6190")
			reference = rows
		})
	}
}
