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

func TestPlayerGravityEffectsParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader = "GravityWatch"
	const (
		x, normalY     = 10.5, -57.75
		ceilingY       = -56
		standingHeight = float64(float32(1.8))
	)
	rows := []struct {
		name, medium, effect string
		amp, duration        int32
		noGravity            bool
		y, gravity, z        float64
		ceiling              string
		ground, slow         bool
	}{
		{"GravityAir", "", "", 0, 0, false, normalY, 0.08, 0, "", false, false},
		{"SlowFallingAir", "", "slow_falling", 0, -1, false, normalY, 0.08, 0, "", false, false},
		{"SlowFallingWater", "water", "slow_falling", 0, -1, false, normalY, 0.08, 0, "", false, false},
		{"SlowFallingLava", "lava", "slow_falling", 0, -1, false, normalY, 0.08, 0, "", false, false},
		{"SlowAirNoGravity", "", "slow_falling", 0, -1, true, normalY, 0.08, 0, "", false, false},
		{"SlowWetNoGravity", "water", "slow_falling", 0, -1, true, normalY, 0.08, 0, "", false, false},
		{"SlowLavaNoGrav", "lava", "slow_falling", 0, -1, true, normalY, 0.08, 0, "", false, false},
		{"LevitateNoGrav", "", "levitation", 0, -1, true, normalY, 0.08, 0, "", false, false},
		{"LevitateAmpTwo", "", "levitation", 2, -1, false, normalY, 0.08, 0, "", false, false},
		{"LevitateWaterTwo", "water", "levitation", 2, -1, false, normalY, 0.08, 0, "", false, false},
		{"LevitateLavaTwo", "lava", "levitation", 2, -1, false, normalY, 0.08, 0, "", false, false},
		{"LevitateExpires", "", "levitation", 0, 5, false, normalY, 0.08, 0, "", false, false},
		{"SlowFallExpires", "", "slow_falling", 0, 5, false, normalY, 0.08, 0, "", false, false},
		{"SlowWaterExpires", "water", "slow_falling", 0, 5, false, normalY, 0.08, 0, "", false, false},
		{"LevitateGround", "", "levitation", 0, -1, false, -57, 0.08, 0, "", true, false},
		{"LevitateCeiling", "", "levitation", 2, -1, false, -57.85, 0.08, 0, "stone", false, false},
		{"SlowAfterLev", "", "levitation", 0, 5, false, normalY, 0.08, 0, "", false, true},
		{"RevGravityOpen", "", "", 0, 0, false, -57.9, -0.08, -8.5, "air", false, false},
		{"RevGravityRoof", "", "", 0, 0, false, -57.9, -0.08, -12.5, "stone", false, false},
		{"ExpiryAir", "", "levitation", 2, 5, false, -57.875, 0.08, -16.5, "air", false, false},
		{"ExpiryRoof", "", "levitation", 2, 5, false, -57.875, 0.08, -20.5, "stone", false, false},
	}
	positionZ := func(i int) float64 {
		if z := rows[i].z; z != 0 {
			return z
		}
		return 8.5 + float64(i)*3
	}
	seed := filepath.Join(t.TempDir(), "world")
	names := []string{loader}
	for i, row := range rows {
		names = append(names, row.name)
		saved := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{x, row.y, positionZ(i)}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"active_effects": nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"id": "minecraft:fire_resistance", "duration": int32(-1)},
			}},
		}
		if row.gravity != 0.08 {
			saved["attributes"] = nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"id": "minecraft:gravity", "base": row.gravity},
			}}
		}
		if row.effect != "" {
			effects := saved["active_effects"].(nbt.List)
			effects.Items = append(effects.Items, map[string]any{"id": "minecraft:" + row.effect, "duration": row.duration, "amplifier": row.amp})
			saved["active_effects"] = effects
		}
		if row.noGravity {
			saved["NoGravity"] = int8(1)
		}
		if row.ground {
			saved["OnGround"] = int8(1)
		}
		if row.slow {
			effects := saved["active_effects"].(nbt.List)
			effects.Items = append(effects.Items, map[string]any{"id": "minecraft:slow_falling", "duration": int32(-1)})
			saved["active_effects"] = effects
		}
		writeColdNativePlayer(t, seed, row.name, saved)
	}
	for _, target := range []struct {
		name            string
		vanilla, frozen bool
	}{
		{"vanilla", true, true},
		{"mc-go", false, true},
		{"vanilla-running", true, false},
		{"mc-go-running", false, false},
	} {
		t.Run(target.name, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			cpWorld(t, seed, worldDir)
			var addr string
			if !target.vanilla {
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
			var age int64
			if target.frozen {
				movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
				age = d.age()
			}
			movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")
			for i, row := range rows {
				if !target.frozen {
					switch row.name {
					case "LevitateExpires", "SlowFallExpires", "SlowWaterExpires",
						"RevGravityOpen", "RevGravityRoof", "ExpiryAir", "ExpiryRoof":
					default:
						continue
					}
				}
				t.Run(row.name, func(t *testing.T) {
					z := positionZ(i)
					if row.medium != "" {
						cells := fmt.Sprintf("fill 9 -58 %d 11 -56 %d minecraft:%s[level=0]", int(z)-1, int(z)+1, row.medium)
						movingBorderReply(t, d.command(cells), "commands.fill.success")
						for _, y := range []int{-58, -56} {
							cell := fmt.Sprintf("10 %d %d minecraft:%s[level=0]", y, int(z), row.medium)
							movingBorderReply(t, d.command("execute if block "+cell), "commands.execute.conditional.pass")
						}
					}
					if row.ground {
						cell := fmt.Sprintf("10 -58 %d minecraft:stone", int(z))
						movingBorderReply(t, d.command("setblock "+cell), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell), "commands.execute.conditional.pass")
					}
					if row.ceiling != "" {
						cell := fmt.Sprintf("10 %d %d minecraft:%s", ceilingY, int(math.Floor(z)), row.ceiling)
						if row.ceiling == "stone" {
							movingBorderReply(t, d.command("setblock "+cell), "commands.setblock.success")
						}
						movingBorderReply(t, d.command("execute if block "+cell), "commands.execute.conditional.pass")
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, p := range actor.InitialPackets() {
						clock.score(t, p)
					}
					hasEffect := func(frame int32) bool {
						return row.effect != "" && (row.duration == -1 || frame < row.duration)
					}
					next := func(vy float64, frame int32) float64 {
						const airDrag = float64(float32(0.98))
						const waterDrag = float64(float32(0.8))
						gravity := row.gravity
						if row.noGravity {
							gravity = 0
						}
						if math.Abs(vy) < 0.003 {
							vy = 0
						}
						if row.ceiling == "stone" && vy > ceilingY-(row.y+standingHeight) {
							vy = 0
						}
						levitating := row.effect == "levitation" && hasEffect(frame)
						slow := row.slow || row.effect == "slow_falling" && hasEffect(frame)
						if slow && vy <= 0 {
							gravity = min(gravity, 0.01)
						}
						switch row.medium {
						case "lava":
							return vy*0.5 - gravity/4
						case "water":
							dragged := vy * waterDrag
							if gravity != 0 && vy <= 0 && math.Abs(dragged-gravity/16) < 0.003 {
								return -0.003
							}
							return dragged - gravity/16
						}
						if levitating {
							lift := 0.05 * float64(row.amp+1)
							return (vy + (lift-vy)*0.2) * airDrag
						}
						return (vy - gravity) * airDrag
					}
					var tx, frame, counted int32
					var motion [3]float64
					var expected float64
					sample := func() (int32, [3]float64) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						checkJumpProbePose(t, "gravity effect pose", tag, [3]float64{x, row.y, z})
						wantGround := int8(0)
						if row.ground && frame <= 1 {
							wantGround = 1
						}
						if tag["OnGround"] != wantGround || tag["Health"] != float32(20) ||
							(tag["NoGravity"] == int8(1)) != row.noGravity {
							t.Fatalf("frame %d OnGround=%v Health=%v NoGravity=%v, want %d, 20, %t",
								frame, tag["OnGround"], tag["Health"], tag["NoGravity"], wantGround, row.noGravity)
						}
						effects, _ := tag["active_effects"].(nbt.List)
						found, foundSlow := false, false
						for _, item := range effects.Items {
							effect, _ := item.(map[string]any)
							if effect["id"] == "minecraft:"+row.effect {
								found = true
								wantDuration := row.duration
								if wantDuration >= 0 {
									wantDuration -= frame
								}
								var wantAmp any
								if row.amp != 0 {
									wantAmp = int8(row.amp)
								}
								if effect["amplifier"] != wantAmp || effect["duration"] != wantDuration {
									t.Fatalf("frame %d active effect %v, want amplifier %d and duration %d",
										frame, effect, row.amp, wantDuration)
								}
							}
							if effect["id"] == "minecraft:slow_falling" {
								foundSlow = true
							}
						}
						if found != hasEffect(frame) || row.slow && !foundSlow {
							t.Fatalf("frame %d has effects %v, want effect %s active=%t and additional slow falling=%t",
								frame, effects, row.effect, hasEffect(frame), row.slow)
						}
						return frame, playerJumpNBTMotion(t, tag)
					}
					for {
						frame, motion = sample()
						for ; counted < frame; counted++ {
							expected = next(expected, counted+1)
						}
						if want := [3]float64{0, expected, 0}; motion != want {
							t.Fatalf("frame %d Motion = %.17g, want %.17g", frame, motion, want)
						}
						if frame >= 8 {
							break
						}
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
					}
					t.Logf("checked through player frame %d, Motion=%g", frame, motion)
					if row.name == "SlowFallingWater" || row.name == "LevitateAmpTwo" {
						movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
						saved := readPlayerSaveNBT(t, worldDir, row.name)
						checkJumpProbePose(t, "saved gravity effect pose", saved, [3]float64{x, row.y, z})
						savedMotion := playerJumpNBTMotion(t, saved)
						afterSave, _ := sample()
						for vy, at := expected, frame; ; vy, at = next(vy, at+1), at+1 {
							if savedMotion == [3]float64{0, vy, 0} {
								break
							}
							if at >= afterSave {
								t.Fatalf("saved Motion %.17g is outside the live effect recurrence", savedMotion)
							}
						}
					}

				})
			}
			if target.frozen {
				d.expectAge(age)
			}
		})
	}
}
