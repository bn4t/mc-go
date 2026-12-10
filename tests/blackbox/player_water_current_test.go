//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerWaterCurrentMotionParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader = "CurrentWatch"
	const x, normalY, banked = 10.5, -57.75, 4.25
	const drag = float64(float32(.8))
	rows := []struct {
		name    string
		y       float64
		blockY  int
		levels  []int
		wet     bool
		axis    int
		push    float64
		gravity float64
	}{
		{"CurrentDry", normalY, -58, nil, false, 0, 0, 0},
		{"CurrentStill", normalY, -58, []int{0, 0, 0}, true, 0, 0, 0},
		{"CurrentEast", normalY, -58, []int{0, 2, 4}, true, 0, .014, 0},
		{"CurrentWest", normalY, -58, []int{4, 2, 0}, true, 0, -.014, 0},
		{"CurrentFalls", normalY, -58, []int{8}, true, 1, -.014, 0},
		{"CurrentShallow", -57.35, -58, []int{0, 2, 4}, true, 0, .014, 0},
		{"CurrentAbove", -57.32, -58, []int{0, 2, 4}, false, 0, 0, 0},
		{"CurrentHead", normalY, -56, []int{0, 2, 4}, true, 0, .014, 0},
		{"CurrentGravity", normalY, -58, []int{0, 2, 4}, true, 0, .014, .08},
	}
	seed := filepath.Join(t.TempDir(), "world")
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
			"fall_distance":  banked,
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
					if row.name == "CurrentFalls" {
						column := fmt.Sprintf("fill 11 -58 %d 11 -57 %d minecraft:stone", int(z), int(z))
						movingBorderReply(t, d.command(column), "commands.fill.success")
					}
					for j, level := range row.levels {
						blockX := 9 + j
						if len(row.levels) == 1 {
							blockX = 10
						}
						cell := fmt.Sprintf("%d %d %d minecraft:water[level=%d]", blockX, row.blockY, int(z), level)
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
					sample := func() (int32, [3]float64) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						checkJumpProbePose(t, "water current pose", tag, [3]float64{x, row.y, z})
						if (tag["NoGravity"] == int8(1)) != (row.gravity == 0) || tag["Health"] != float32(20) || tag["OnGround"] != int8(0) {
							t.Fatalf("frame %d has NoGravity=%v Health=%v OnGround=%v", frame, tag["NoGravity"], tag["Health"], tag["OnGround"])
						}
						distance := float64(banked)
						if row.wet && frame > 0 {
							distance = 0
						}
						if got := tag["fall_distance"]; got != distance {
							t.Fatalf("frame %d fall_distance = %T(%v), want %g", frame, got, got, distance)
						}
						return frame, playerJumpNBTMotion(t, tag)
					}
					var expected [3]float64
					var last, frame int32
					var motion [3]float64
					push := row.push
					if row.name == "CurrentShallow" {
						push *= (float64(row.blockY) + float64(float32(6.0/9.0))) - row.y
					}
					for {
						frame, motion = sample()
						for ; last < frame; last++ {
							kick := push
							if push != 0 && math.Abs(expected[0]) < .003 && math.Abs(expected[2]) < .003 && math.Abs(push) < .0045 {
								kick = math.Copysign(.0045000000000000005, push)
							}
							expected[row.axis] = (expected[row.axis] + kick) * drag
							if row.gravity != 0 {
								expected[1] = expected[1]*drag - row.gravity/16
							}
						}
						if motion != expected {
							t.Fatalf("frame %d Motion = %.17g, want %.17g", frame, motion, expected)
						}
						if frame >= 15 {
							break
						}
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
					}
					t.Logf("checked current through player frame %d, Motion=%g", frame, motion)
					if row.name == "CurrentEast" {
						clearFlow := fmt.Sprintf("fill 9 -58 %d 11 -58 %d minecraft:water[level=0]", int(z), int(z))
						movingBorderReply(t, d.command(clearFlow), "commands.fill.success")
						before := motion[0]
						for limit := frame + 8; motion[0] >= before && frame < limit; {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, motion = sample()
						}
						if !(motion[0] > 0 && motion[0] < before) {
							t.Fatalf("water motion did not begin decaying after removing the gradient: before %g, after %v", before, motion)
						}
						if err := actor.Move(x, row.y, z, 0, 0, false); err != nil {
							t.Fatal(err)
						}
						expected, last = motion, frame
						for until := frame + 6; frame < until; {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, motion = sample()
							for ; last < frame; last++ {
								expected[0] *= drag
							}
							if motion != expected {
								t.Fatalf("still water frame %d Motion = %.17g, want %.17g", frame, motion, expected)
							}
						}
						drain := fmt.Sprintf("fill 9 -58 %d 11 -58 %d minecraft:air", int(z), int(z))
						movingBorderReply(t, d.command(drain), "commands.fill.success")
						waitColdMotionFrame(t, ctx, actor, &clock, frame+2)
						frame, motion = sample()
						if motion[0] <= 0 {
							t.Fatalf("exiting water discarded current-driven Motion %v", motion)
						}
						expected, last = motion, frame
						const airDrag = float64(float32(.91))
						for until := frame + 6; frame < until; {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, motion = sample()
							for ; last < frame; last++ {
								expected[0] *= airDrag
							}
							if motion != expected {
								t.Fatalf("dry exit frame %d Motion = %.17g, want %.17g", frame, motion, expected)
							}
						}
					}
				})
			}
			d.expectAge(age)
		})
	}
}
