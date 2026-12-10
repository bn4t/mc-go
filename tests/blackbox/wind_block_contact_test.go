//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"mc-go/conformance"
)

func TestWindChargeBlockContactParity(t *testing.T) {
	const player = "WindBlock"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(player)}, nil)
	defer targets.cleanup()
	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, player)
			defer client.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: client}
			if err := client.Command("tp @s 4.5 -60 8.5 0 0"); err != nil {
				t.Fatal(err)
			}
			waitReconfigurationPosition(t, ctx, client, [3]float64{4.5, -60, 8.5}, 0, 0)
			d.command("tick freeze")
			movingBorderReply(t, d.command("execute if block 8 -61 8 minecraft:grass_block"), "commands.execute.conditional.pass")

			for _, row := range []struct {
				name, block      string
				position, motion [3]float64
				center           [3]float64
				pigX             float64
				pigHealth        int
			}{
				{"embedded", "", [3]float64{8.5, -60.2, 8.5}, [3]float64{0, -0.2, 0}, [3]float64{8.5, -59.9503, 8.5}, 0, 0},
				{"vertical", "", [3]float64{8.5, -59.875, 8.5}, [3]float64{0, -0.4, 0}, [3]float64{8.5, -59.75, 8.5}, 0, 0},
				{"oblique", "", [3]float64{8.5, -59.875, 8.5}, [3]float64{0.8, -0.4, 0}, [3]float64{8.75, -59.75, 8.5}, 0, 0},
				{"crossed_wall", "stone", [3]float64{10.5, -58.5, 8.5}, [3]float64{3, 0, 0}, [3]float64{11.75, -58.5, 8.5}, 0, 0},
				{"above_slab", "stone_slab[type=bottom]", [3]float64{10.5, -58.25, 8.5}, [3]float64{1.5, 0, 0}, [3]float64{}, 0, 0},
				{"into_slab", "stone_slab[type=bottom]", [3]float64{10.5, -58.75, 8.5}, [3]float64{3, 0, 0}, [3]float64{11.75, -58.75, 8.5}, 0, 0},
				{"mob_before_wall", "stone", [3]float64{10.5, -58.5, 8.5}, [3]float64{3, 0, 0}, [3]float64{10.95000001192093, -58.5, 8.5}, 11.4, 9},
				{"mob_flush_with_wall", "stone", [3]float64{10.5, -58.5, 8.5}, [3]float64{3, 0, 0}, [3]float64{11.75, -58.5, 8.5}, 12.449999988079071, 10},
				{"mob_behind_wall", "stone", [3]float64{10.5, -58.5, 8.5}, [3]float64{3, 0, 0}, [3]float64{11.75, -58.5, 8.5}, 13.5, 10},
			} {
				if row.block != "" {
					const wall = "12 -59 8 minecraft:"
					d.command("setblock " + wall + row.block)
					movingBorderReply(t, d.command("execute if block "+wall+row.block), "commands.execute.conditional.pass")
				}
				const selector = "@e[type=minecraft:wind_charge,limit=1]"
				pig := "@e[tag=WindBlock_" + row.name + ",limit=1]"
				checkPigHealth := func(want int) {
					t.Helper()
					args := movingBorderReply(t, d.command("data get entity "+pig+" Health"), "commands.data.entity.query")
					if len(args) != 2 || playerRotationTextBB(args[1]) != fmt.Sprintf("%d.0f", want) {
						t.Fatalf("%s pig health receipt %#v, want %d", row.name, args, want)
					}
				}
				if row.pigX != 0 {
					summon := fmt.Sprintf(`summon minecraft:pig %g -58.75 8.5 {NoAI:1b,NoGravity:1b,Tags:["WindBlock_%s"]}`, row.pigX, row.name)
					movingBorderReply(t, d.command(summon), "commands.summon.success")
					checkPigHealth(10)
				}
				launch := fmt.Sprintf("summon minecraft:wind_charge %g %g %g {Motion:[%gd,%gd,%gd]}", row.position[0], row.position[1], row.position[2], row.motion[0], row.motion[1], row.motion[2])
				age := d.age()
				movingBorderReply(t, d.command(launch), "commands.summon.success")
				if pos, motion := windEntityDataVector(t, d, selector, "Pos"), windEntityDataVector(t, d, selector, "Motion"); pos != row.position || motion != row.motion {
					t.Fatalf("%s starts at %v with %v, want %v with %v", row.name, pos, motion, row.position, row.motion)
				}
				d.expectAge(age)

				const explodeID = 0x24
				var blasts []explodePkt
				command := func(input string) []conformance.Packet {
					packets := capturePlayCommand(t, client, input, explodeID)
					for _, p := range packets {
						if p.ID == explodeID {
							blasts = append(blasts, decodeExplode(t, p.Data))
						}
					}
					return packets
				}
				movingBorderReply(t, command("tick step 1"), "commands.tick.step.success")
				for {
					args := movingBorderReply(t, command("time query gametime"), "commands.time.query.gametime")
					if len(args) == 1 && args[0] == age+1 {
						break
					}
					if len(args) != 1 || args[0] != age || ctx.Err() != nil {
						t.Fatalf("%s game time: %v after step from %d", row.name, args, age)
					}
					time.Sleep(10 * time.Millisecond)
				}
				if row.center == ([3]float64{}) {
					movingBorderReply(t, command("execute positioned 12.1 -58.25 8.5 if entity @e[type=minecraft:wind_charge,distance=..0.000001]"), "commands.execute.conditional.pass_count")
					if len(blasts) != 0 {
						t.Fatalf("%s burst in the empty half of the slab: %+v", row.name, blasts)
					}
					movingBorderReply(t, d.command("kill "+selector), "commands.kill.success.single")
					continue
				}
				movingBorderReply(t, command("execute unless entity "+selector), "commands.execute.conditional.pass")
				if len(blasts) != 1 || blasts[0].radius != 1.2 || blasts[0].hasKB {
					t.Fatalf("%s expected one wind burst without player knockback: %+v", row.name, blasts)
				}
				got := [3]float64{blasts[0].x, blasts[0].y, blasts[0].z}
				for axis := range got {
					if !(math.Abs(got[axis]-row.center[axis]) <= 1e-9) {
						t.Fatalf("%s burst center %v, want %v", row.name, got, row.center)
					}
				}
				t.Logf("%s burst at %v", row.name, got)
				if row.pigX != 0 {
					checkPigHealth(row.pigHealth)
					movingBorderReply(t, d.command("kill "+pig), "commands.kill.success.single")
				}
			}
		})
	}
}
