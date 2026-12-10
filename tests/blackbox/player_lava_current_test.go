//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerLavaCurrentMotionParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader = "LavaWatch"
	const leaving = "LavaCurrentDeepG"
	const x, normalY, fallDistance = 10.5, -57.75, 4.25
	const shallowDrag = float64(float32(0.8))
	const lavaPush = 0.0023333333333333335
	rows := []struct {
		name                        string
		y                           float64
		blockY                      int
		levels                      []int
		axis                        int
		push, verticalDrag, gravity float64
	}{
		{"LavaCurrentDry", normalY, -58, nil, 0, 0, 0.5, 0},
		{"LavaCurrentStill", normalY, -58, []int{0, 0, 0}, 0, 0, 0.5, 0},
		{"LavaCurrentEast", normalY, -58, []int{0, 2, 4}, 0, lavaPush, 0.5, 0},
		{"LavaCurrentWest", normalY, -58, []int{4, 2, 0}, 0, -lavaPush, 0.5, 0},
		{"LavaCurrentDeep", normalY, -58, []int{8}, 1, -lavaPush, 0.5, 0},
		{"LavaShallow", -57.15, -58, []int{8}, 1, -lavaPush, shallowDrag, 0},
		{"LavaCurrentAbove", -57.1, -58, []int{8}, 1, 0, 0.5, 0},
		{"LavaCurrentHead", normalY, -56, []int{0, 2, 4}, 0, lavaPush, 0.5, 0},
		{leaving, normalY, -58, []int{8}, 1, -lavaPush, 0.5, 0.08},
		{"LavaShallowGrav", -57.15, -58, []int{8}, 1, -lavaPush, shallowDrag, 0.08},
	}
	seed := filepath.Join(t.TempDir(), "world")
	pack := filepath.Join(seed, "datapacks", "lava_current")
	for name, contents := range map[string]string{
		"pack.mcmeta": `{"pack":{"description":"Lava current probe","min_format":107,"max_format":107}}`,
		"data/lava_current/function/drain.mcfunction": "execute store result storage lava_current:probe exit_frame int 1 run scoreboard players get " + leaving + " " + coldMotionObjective + "\n" +
			"fill ~ ~-6 ~ ~ ~ ~ minecraft:air\n",
	} {
		path := filepath.Join(pack, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	names := []string{loader}
	for i, row := range rows {
		names = append(names, row.name)
		saved := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{x, row.y, 8.5 + float64(i)*3}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  fallDistance,
			"active_effects": nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"id": "minecraft:fire_resistance", "duration": int32(-1)},
			}},
		}
		if row.gravity == 0 {
			saved["NoGravity"] = int8(1)
		}
		writeColdNativePlayer(t, seed, row.name, saved)
	}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			cpWorld(t, seed, worldDir)
			var addr string
			if target == "mc-go" {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				defer stop()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			} else {
				address, stop := startVanillaInDir(t, jar, expiryPort(t), map[string]string{
					"view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
				}, map[string]string{"ops.json": opsJSONFor(names...)}, filepath.Dir(worldDir))
				defer stop()
				addr = address
			}
			ctx, cancel := context.WithTimeout(t.Context(), 85*time.Second)
			defer cancel()
			watch := compactSaveOpen(t, ctx, addr, 776, loader)
			defer watch.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: watch}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")
			for i, row := range rows {
				t.Run(row.name, func(t *testing.T) {
					z := 8.5 + float64(i)*3
					floor := fmt.Sprintf("fill 9 -59 %d 11 -59 %d minecraft:stone", int(z)-1, int(z)+1)
					movingBorderReply(t, d.command(floor), "commands.fill.success")
					if len(row.levels) == 1 {
						column := fmt.Sprintf("fill 11 %d %d 11 %d %d minecraft:stone", row.blockY, int(z), row.blockY+1, int(z))
						movingBorderReply(t, d.command(column), "commands.fill.success")
					}
					for j, level := range row.levels {
						blockX := 9 + j
						if len(row.levels) == 1 {
							blockX = 10
						}
						cell := fmt.Sprintf("%d %d %d minecraft:lava[level=%d]", blockX, row.blockY, int(z), level)
						movingBorderReply(t, d.command("setblock "+cell), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell), "commands.execute.conditional.pass")
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, p := range actor.InitialPackets() {
						clock.score(t, p)
					}
					var tx int32
					checkFallDistance := true
					sample := func() (int32, [3]float64) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						checkJumpProbePose(t, "lava current pose", tag, [3]float64{x, row.y, z})
						if (tag["NoGravity"] == int8(1)) != (row.gravity == 0) || tag["Health"] != float32(20) || tag["OnGround"] != int8(0) {
							t.Fatalf("frame %d has NoGravity=%v Health=%v OnGround=%v", frame, tag["NoGravity"], tag["Health"], tag["OnGround"])
						}
						if checkFallDistance {
							want := float64(fallDistance)
							if row.push != 0 || row.name == "LavaCurrentStill" {
								want = math.Ldexp(want, -int(max(0, frame-1)))
							}
							if got := tag["fall_distance"]; got != want {
								t.Fatalf("frame %d fall_distance = %T(%v), want %g", frame, got, got, want)
							}
						}
						return frame, playerJumpNBTMotion(t, tag)
					}
					wanted := func(motion [3]float64) [3]float64 {
						kick := row.push
						if kick != 0 && math.Abs(motion[0]) < 0.003 {
							kick = math.Copysign(0.0045000000000000005, kick)
						}
						motion[row.axis] += kick
						motion[0] *= 0.5
						motion[1] *= row.verticalDrag
						if row.verticalDrag == shallowDrag {
							motion[1] -= row.gravity / 16
						}
						motion[1] -= row.gravity / 4
						return motion
					}
					var frame, evaluated int32
					var expected, motion [3]float64
					for {
						frame, motion = sample()
						for ; evaluated < frame; evaluated++ {
							expected = wanted(expected)
						}
						if motion != expected {
							t.Fatalf("frame %d Motion = %.17g, want %.17g", frame, motion, expected)
						}
						if frame >= 15 {
							break
						}
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
					}
					t.Logf("checked through player frame %d, Motion=%g", frame, motion)
					switch row.name {
					case "LavaCurrentEast":
						movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
						saved := readPlayerSaveNBT(t, worldDir, row.name)
						checkJumpProbePose(t, "saved lava current pose", saved, [3]float64{x, row.y, z})
						savedMotion := playerJumpNBTMotion(t, saved)
						afterSave, _ := sample()
						for candidate, at := motion, frame; ; candidate, at = wanted(candidate), at+1 {
							if candidate == savedMotion {
								break
							}
							if at >= afterSave {
								t.Fatalf("saved Motion %.17g is outside the live current recurrence", savedMotion)
							}
						}
						still := fmt.Sprintf("fill 9 -58 %d 11 -58 %d minecraft:lava[level=0]", int(z), int(z))
						movingBorderReply(t, d.command(still), "commands.fill.success")
						if err := actor.Move(x, row.y, z, 0, 0, false); err != nil {
							t.Fatal(err)
						}
						waitColdMotionFrame(t, ctx, actor, &clock, afterSave+5)
						frame, motion = sample()
						if motion != [3]float64{} {
							t.Fatalf("still lava frame %d retained residual horizontal Motion %v", frame, motion)
						}
					case "LavaShallow":
						still := fmt.Sprintf("setblock 10 -58 %d minecraft:lava[level=0]", int(z))
						movingBorderReply(t, d.command(still), "commands.setblock.success")
						if err := actor.Move(x, row.y, z, 0, 0, false); err != nil {
							t.Fatal(err)
						}
						waitColdMotionFrame(t, ctx, actor, &clock, frame+2)
						frame, motion = sample()
						if motion[1] >= -0.003 {
							t.Fatalf("still shallow lava did not carry incoming vertical Motion %v", motion)
						}
						expected, evaluated = motion, frame
						for until := frame + 6; frame < until; {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, motion = sample()
							for ; evaluated < frame; evaluated++ {
								if math.Abs(expected[1]) < 0.003 {
									expected[1] = 0
								}
								expected[1] *= shallowDrag
							}
							if motion != expected {
								t.Fatalf("still shallow lava frame %d Motion = %.17g, want %.17g", frame, motion, expected)
							}
						}
					case leaving:
						cell := fmt.Sprintf("10 -58 %d", int(z))
						d.command("execute positioned " + cell + " run function lava_current:drain")
						movingBorderReply(t, d.command("execute if block "+cell+" minecraft:air"), "commands.execute.conditional.pass")
						floor := fmt.Sprintf("10 -59 %d", int(z))
						movingBorderReply(t, d.command("execute if block "+floor+" minecraft:air"), "commands.execute.conditional.pass")
						exit := readEndReturnInteger(t, d, "data get storage lava_current:probe exit_frame", "commands.data.storage.query")
						if exit < frame {
							t.Fatalf("drain was recorded at frame %d before current frame %d", exit, frame)
						}
						for ; evaluated < exit; evaluated++ {
							expected = wanted(expected)
						}
						checkFallDistance = false
						for until := exit + 6; frame < until; {
							waitColdMotionFrame(t, ctx, actor, &clock, max(exit, frame)+1)
							frame, motion = sample()
							for ; evaluated < frame; evaluated++ {
								expected[1] = (expected[1] - row.gravity) * float64(float32(0.98))
							}
							if motion != expected {
								t.Fatalf("lava exit frame %d Motion = %.17g, want %.17g", frame, motion, expected)
							}
						}
					}
				})
			}
			d.expectAge(age)
		})
	}
}
