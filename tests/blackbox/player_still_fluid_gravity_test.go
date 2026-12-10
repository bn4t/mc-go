//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerStillFluidGravityParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader = "LiquidWatch"
	const x, normalY = 10.5, -57.75
	rows := []struct {
		name, medium         string
		y                    float64
		blockTop             int
		submerged, noGravity bool
	}{
		{"StillDryGravity", "", normalY, -58, false, false},
		{"StillWaterDeep", "water", normalY, -56, true, false},
		{"StillWaterShoal", "water", -57.15, -58, true, false},
		{"StillWaterAbove", "water", -57.105, -58, false, false},
		{"StillLavaDeep", "lava", normalY, -56, true, false},
		{"StillLavaShoal", "lava", -57.15, -58, true, false},
		{"StillLavaAbove", "lava", -57.105, -58, false, false},
		{"StillWaterFloor", "water", -57.9975, -58, true, false},
		{"StillLavaFloor", "lava", -57.9975, -58, true, false},
		{"StillDryNoGrav", "", normalY, -58, false, true},
		{"StillWaterNoGrav", "water", normalY, -56, true, true},
		{"AboveWaterNoGrav", "water", -57.105, -58, false, true},
		{"StillLavaNoGrav", "lava", normalY, -56, true, true},
		{"AboveLavaNoGrav", "lava", -57.105, -58, false, true},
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
			"active_effects": nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"id": "minecraft:fire_resistance", "duration": int32(-1)},
			}},
		}
		if row.noGravity {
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
					floor := row.name == "StillWaterFloor" || row.name == "StillLavaFloor"
					if row.medium != "" {
						cells := fmt.Sprintf("fill 9 -58 %d 11 %d %d minecraft:%s[level=0]", int(z)-1, row.blockTop, int(z)+1, row.medium)
						movingBorderReply(t, d.command(cells), "commands.fill.success")
						for _, by := range []int{-58, row.blockTop} {
							at := fmt.Sprintf("10 %d %d minecraft:%s[level=0]", by, int(z), row.medium)
							movingBorderReply(t, d.command("execute if block "+at), "commands.execute.conditional.pass")
						}
					}
					if floor {
						at := fmt.Sprintf("10 -59 %d minecraft:stone", int(z))
						movingBorderReply(t, d.command("setblock "+at), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+at), "commands.execute.conditional.pass")
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, p := range actor.InitialPackets() {
						clock.score(t, p)
					}
					var tx, frame, counted int32
					var expected float64
					var motion [3]float64
					const gravity = 0.08
					const waterDrag = float64(float32(0.8))
					air := func(vy float64) float64 {
						return (vy - gravity) * float64(float32(0.98))
					}
					liquid := func(vy float64) float64 {
						if floor {
							vy = 0
						}
						if row.medium == "water" {
							return vy*waterDrag - gravity/16
						}
						if floor || row.blockTop == -56 {
							return vy*0.5 - gravity/4
						}
						return vy*waterDrag - gravity/16 - gravity/4
					}
					next := air
					if row.submerged {
						next = liquid
					}
					if row.noGravity {
						next = func(float64) float64 { return 0 }
					}
					poseY := row.y
					sample := func() (int32, [3]float64) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						checkJumpProbePose(t, "still fluid pose", tag, [3]float64{x, poseY, z})
						wantAir := 300
						if row.medium == "water" && row.blockTop == -56 {
							wantAir -= int(frame)
						}
						wantGround := int8(0)
						if floor && frame >= 2 {
							wantGround = 1
						}
						if tag["Health"] != float32(20) || tag["OnGround"] != wantGround ||
							(tag["NoGravity"] == int8(1)) != row.noGravity || tag["Air"] != int16(wantAir) {
							t.Fatalf("frame %d Health=%v OnGround=%v NoGravity=%v Air=%v, want 20, %d, %t, and %d",
								frame, tag["Health"], tag["OnGround"], tag["NoGravity"], tag["Air"], wantGround, row.noGravity, wantAir)
						}
						return frame, playerJumpNBTMotion(t, tag)
					}
					for {
						frame, motion = sample()
						for ; counted < frame; counted++ {
							expected = next(expected)
						}
						if want := [3]float64{0, expected, 0}; motion != want {
							t.Fatalf("frame %d Motion = %.17g, want %.17g", frame, motion, want)
						}
						end := int32(8)
						if row.name == "StillWaterAbove" || row.name == "StillLavaAbove" {
							end = 4
						}
						if frame >= end {
							break
						}
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
					}
					t.Logf("checked through player frame %d, Motion=%g", frame, motion)
					if row.name == "StillWaterAbove" || row.name == "StillLavaAbove" {
						crossSurface := func(y float64, before, after func(float64) float64) {
							t.Helper()
							poseY = y
							if err := actor.Move(x, poseY, z, 0, 0, false); err != nil {
								t.Fatal(err)
							}
							priorFrame, priorMotion := frame, expected
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, motion = sample()
							// The move can arrive on either side of a player tick.
							// Bracket the switch between the last old pose and the
							// first new pose while requiring continuous velocity.
							matches := false
							for lastOld := priorFrame; lastOld <= frame; lastOld++ {
								vy := priorMotion
								for at := priorFrame; at < frame; at++ {
									if at < lastOld {
										vy = before(vy)
									} else {
										vy = after(vy)
									}
								}
								if motion == [3]float64{0, vy, 0} {
									matches = true
									break
								}
							}
							if !matches {
								t.Fatalf("frame %d after moving to %g lost the prior Motion %.17g, got %.17g", frame, y, priorMotion, motion)
							}
							expected, counted = motion[1], frame
							for until := frame + 4; frame < until; {
								waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
								frame, motion = sample()
								for ; counted < frame; counted++ {
									expected = after(expected)
								}
								if want := [3]float64{0, expected, 0}; motion != want {
									t.Fatalf("frame %d after moving to %g Motion = %.17g, want %.17g", frame, y, motion, want)
								}
							}
						}
						crossSurface(-57.15, air, liquid)
						crossSurface(row.y, liquid, air)
					}
					if row.name == "StillWaterDeep" || row.name == "StillLavaShoal" {
						movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
						saved := readPlayerSaveNBT(t, worldDir, row.name)
						checkJumpProbePose(t, "saved still fluid pose", saved, [3]float64{x, row.y, z})
						savedMotion := playerJumpNBTMotion(t, saved)
						afterSave, _ := sample()
						for vy, at := expected, frame; ; vy, at = next(vy), at+1 {
							if savedMotion == [3]float64{0, vy, 0} {
								break
							}
							if at >= afterSave {
								t.Fatalf("saved Motion %.17g is outside the live still fluid recurrence", savedMotion)
							}
						}
					}

				})
			}
			d.expectAge(age)
		})
	}
}
