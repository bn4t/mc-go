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

func TestPlayerBubbleColumnMotionParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader = "BubbleWatch"
	const x, normalY, banked = 10.5, -57.75, 4.25
	type columnCell struct {
		y     int
		block string
	}
	const (
		up    = "minecraft:bubble_column[drag=false]"
		down  = "minecraft:bubble_column[drag=true]"
		water = "minecraft:water[level=0]"
	)
	rows := []struct {
		name  string
		y     float64
		cells []columnCell
		wet   bool
	}{
		{"BubbleDry", normalY, nil, false},
		{"BubbleStill", normalY, []columnCell{{-58, water}, {-57, water}, {-56, water}}, true},
		{"BubbleUpCovered", normalY, []columnCell{{-58, up}, {-57, water}, {-56, water}}, true},
		{"BubbleDnCovered", normalY, []columnCell{{-58, down}, {-57, water}, {-56, water}}, true},
		{"BubbleUpTop", normalY, []columnCell{{-58, up}}, true},
		{"BubbleDownTop", normalY, []columnCell{{-58, down}}, true},
		{"BubbleHeadOnly", normalY, []columnCell{{-56, up}}, true},
		{"BubbleUpTwo", -57.99, []columnCell{{-58, up}, {-57, up}, {-56, up}}, true},
		{"BubbleDownTwo", -57.99, []columnCell{{-58, down}, {-57, down}, {-56, down}}, true},
		{"BubbleDnAirGap", normalY, []columnCell{{-58, down}, {-57, down}, {-56, down}}, true},
		{"BubbleMixed", normalY, []columnCell{{-58, down}, {-57, up}}, true},
		{"BubbleOver", -57.105, []columnCell{{-58, up}}, false},
		{"BubbleUnder", -57.117, []columnCell{{-58, up}}, true},
		{"BubbleAboveBlock", -56.95, []columnCell{{-58, up}}, false},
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
			"NoGravity":      int8(1),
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
					floor := "minecraft:stone"
					if row.name == "BubbleDnAirGap" {
						floor = "minecraft:air"
					}
					base := fmt.Sprintf("10 -59 %d %s", int(z), floor)
					d.command("setblock " + base)
					movingBorderReply(t, d.command("execute if block "+base), "commands.execute.conditional.pass")
					for _, block := range row.cells {
						cell := fmt.Sprintf("10 %d %d %s", block.y, int(z), block.block)
						movingBorderReply(t, d.command("setblock "+cell), "commands.setblock.success")
					}
					for _, block := range row.cells {
						cell := fmt.Sprintf("10 %d %d %s", block.y, int(z), block.block)
						movingBorderReply(t, d.command("execute if block "+cell), "commands.execute.conditional.pass")
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, p := range actor.InitialPackets() {
						clock.score(t, p)
					}
					var tx, last, frame int32
					var motion [3]float64
					var vy float64
					sample := func() (int32, [3]float64, map[string]any) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						checkJumpProbePose(t, "bubble column pose", tag, [3]float64{x, row.y, z})
						if tag["NoGravity"] != int8(1) || tag["Health"] != float32(20) {
							t.Fatalf("frame %d has NoGravity=%v Health=%v", frame, tag["NoGravity"], tag["Health"])
						}
						return frame, playerJumpNBTMotion(t, tag), tag
					}
					for {
						var tag map[string]any
						frame, motion, tag = sample()
						for ; last < frame; last++ {
							vy = expectedBubbleColumnVelocity(row.name, last+1, vy)
						}
						if want := [3]float64{0, vy, 0}; motion != want {
							t.Fatalf("frame %d Motion = %.17g, want %.17g", frame, motion, want)
						}
						wantGround := int8(0)
						if row.name == "BubbleDownTwo" && frame >= 2 {
							wantGround = 1
						}
						wantFall := float64(banked)
						if row.wet && frame > 0 {
							wantFall = 0
						}
						if tag["OnGround"] != wantGround || tag["fall_distance"] != wantFall {
							t.Fatalf("frame %d OnGround=%v fall_distance=%v, want %d and %g", frame, tag["OnGround"], tag["fall_distance"], wantGround, wantFall)
						}
						if frame >= 16 {
							break
						}
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
					}
					t.Logf("checked through player frame %d, Motion=%g", frame, motion)
					if row.name == "BubbleUpTop" {
						movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
						saved := readPlayerSaveNBT(t, worldDir, row.name)
						checkJumpProbePose(t, "saved bubble column pose", saved, [3]float64{x, row.y, z})
						savedMotion := playerJumpNBTMotion(t, saved)
						afterSave, _, _ := sample()
						for at := frame; ; at++ {
							if savedMotion == [3]float64{0, vy, 0} {
								break
							}
							if at >= afterSave {
								t.Fatalf("saved Motion %.17g is outside the live bubble recurrence", savedMotion)
							}
							vy = expectedBubbleColumnVelocity(row.name, at+1, vy)
						}
						still := fmt.Sprintf("10 -58 %d %s", int(z), water)
						movingBorderReply(t, d.command("setblock "+still), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+still), "commands.execute.conditional.pass")
						if err := actor.Move(x, row.y, z, 0, 0, false); err != nil {
							t.Fatal(err)
						}
						waitColdMotionFrame(t, ctx, actor, &clock, afterSave+3)
						frame, motion, _ = sample()
						if motion[1] <= 0 {
							t.Fatalf("still water discarded bubble Motion %v", motion)
						}
						vy, last = motion[1], frame
						for until := frame + 6; frame < until; {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, motion, _ = sample()
							for ; last < frame; last++ {
								vy *= float64(float32(0.8))
							}
							if want := [3]float64{0, vy, 0}; motion != want {
								t.Fatalf("still water frame %d Motion = %.17g, want %.17g", frame, motion, want)
							}
						}
					}

				})
			}
			d.expectAge(age)
		})
	}
}

// The fixed-pose traces isolate covered and exposed impulses and the
// frames where a rising or falling body reaches a different set of cells.
func expectedBubbleColumnVelocity(name string, frame int32, previous float64) float64 {
	const waterDrag = float64(float32(0.8))
	vy := previous * waterDrag
	switch name {
	case "BubbleUpCovered":
		return vy + 0.06
	case "BubbleDnCovered", "BubbleDownTop":
		return vy - 0.03
	case "BubbleUpTop", "BubbleHeadOnly":
		return vy + 0.1
	case "BubbleUpTwo":
		vy = math.Min(0.7, math.Min(0.7, vy+0.06)+0.06)
		if frame >= 3 {
			vy += 0.1
		}
		return vy
	case "BubbleDownTwo":
		return -0.06
	case "BubbleDnAirGap":
		vy = math.Max(-0.3, math.Max(-0.3, vy-0.03)-0.03)
		if frame == 1 {
			vy -= 0.03
		}
		return vy
	case "BubbleMixed":
		return vy - 0.03 + 0.1
	case "BubbleOver", "BubbleUnder":
		edge := 0.117
		if name == "BubbleOver" {
			edge = 0.105
			vy = previous * float64(float32(0.98))
		}
		if previous < edge {
			vy += 0.1
		}
		return vy
	default:
		return 0
	}
}
