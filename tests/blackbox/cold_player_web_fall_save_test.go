//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdPlayerWebFallDistanceNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const startX, shortFallY, landingY, banked = 10.5, -57.5, -60.0, 4.25
	cases := []struct {
		name          string
		startY        float64
		endX, endY    float64
		webX, webY    int
		tickContact   bool
		grounded      bool
		wantDistance  float64
		wantHealth    float32
		wantParticles int8
	}{
		{"WebDescAir", shortFallY, 13.5, -58.5, 0, 0, false, false, 5.25, 17, 0},
		{"WebDescFeet", shortFallY, 13.5, -58.5, 13, -59, false, false, 0, 20, 0},
		{"WebDescCross", shortFallY, 14.5, -58.5, 12, -58, false, false, 0, 20, 0},
		{"WebFallStill", shortFallY, startX, shortFallY, 10, -58, true, false, 0, 20, 0},
		{"WebFallBelow", shortFallY, 13.5, shortFallY, 13, -59, true, false, 0, 20, 0},
		{"WebLandAir", shortFallY, 13.5, landingY, 0, 0, false, true, 0, 17, 0},
		{"WebLandCross", shortFallY, 14.5, landingY, 12, -59, false, true, 0, 20, 1},
		{"WebLandTop", shortFallY, 13.5, landingY, 13, -59, false, true, 0, 17, 0},
		{"WebLandLong", -55, 14.5, landingY, 12, -58, false, true, 0, 18, 1},
		{"WebLandImpact", shortFallY, 13.5, landingY, 13, -59, false, true, 0, 20, 0},
	}
	seed := filepath.Join(t.TempDir(), "world")
	readback := filepath.Join(t.TempDir(), "world")
	if err := os.MkdirAll(filepath.Join(readback, "players", "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	var names []string
	for i, row := range cases {
		names = append(names, row.name)
		position := nbt.List{Elem: nbt.TagDouble, Items: []any{startX, row.startY, 8.5 + float64(i)}}
		saved := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            position,
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  banked,
		}
		if row.name != "WebFallBelow" {
			saved["NoGravity"] = int8(1)
		}
		if row.grounded {
			saved["spawn_extra_particles_on_fall"] = int8(1)
		}
		if row.name == "WebLandImpact" {
			saved[coldImpactKey] = position
		}
		writeColdNativePlayer(t, seed, row.name, saved)
	}

	props := map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	files := map[string]string{"ops.json": opsJSONFor(names...)}
	for _, target := range []string{"vanilla", "mc-go", "vanilla-readback"} {
		if !t.Run(target, func(t *testing.T) {
			worldDir := readback
			if target != "vanilla-readback" {
				worldDir = filepath.Join(t.TempDir(), "world")
				cpWorld(t, seed, worldDir)
			}
			var addr string
			if target == "mc-go" {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				defer stop()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			} else {
				address, stop := startVanillaInDir(t, jar, expiryPort(t), props, files, filepath.Dir(worldDir))
				defer stop()
				addr = address
			}
			for i, row := range cases {
				t.Run(row.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer client.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: client}
					z := 8.5 + float64(i)
					checkPose := func(x, y float64, grounded bool) {
						t.Helper()
						var ground byte
						if grounded {
							ground = 1
						}
						cmd := fmt.Sprintf("execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:%db} run tellraw @s %q",
							x, y, z, ground, "web-fall-pose")
						waitColdFireFrames(t, d, cmd, "web-fall-pose")
					}
					if target == "vanilla-readback" {
						checkPose(row.endX, row.endY, row.grounded)
						checkLiveFallDistance(t, d, "official readback", row.wantDistance)
						return
					}
					if i == 0 {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
					}
					const sensorPos = "14 -60 18"
					checkVibration := row.name == "WebLandCross"
					if checkVibration {
						movingBorderReply(t, d.command("setblock "+sensorPos+" minecraft:sculk_sensor"), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+sensorPos+" minecraft:sculk_sensor[sculk_sensor_phase=inactive]"), "commands.execute.conditional.pass")
					}
					checkPose(startX, row.startY, false)
					checkLiveFallDistance(t, d, "cold input", banked)
					if row.name == "WebLandImpact" {
						if got := windEntityDataVector(t, d, "@s", coldImpactKey); got != ([3]float64{startX, row.startY, z}) {
							t.Fatalf("cold impact = %v, want the starting pose", got)
						}
					} else {
						movingBorderReply(t, d.command("data get entity @s "+coldImpactKey), "arguments.nbtpath.nothing_found")
					}
					var webPos string
					if row.webX != 0 {
						webPos = fmt.Sprintf("%d %d %d", row.webX, row.webY, int(z))
						movingBorderReply(t, d.command("setblock "+webPos+" minecraft:cobweb"), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+webPos+" minecraft:cobweb"), "commands.execute.conditional.pass")
					}
					if row.name == "WebFallBelow" {
						for {
							motion := windEntityDataVector(t, d, "@s", "Motion")
							if motion[1] < -0.6 {
								break
							}
							if ctx.Err() != nil {
								t.Fatalf("descending motion did not reach the web: %v", motion)
							}
							time.Sleep(10 * time.Millisecond)
						}
					}
					if row.endX != startX || row.endY != row.startY {
						if err := client.Move(row.endX, row.endY, z, 0, 0, row.grounded); err != nil {
							t.Fatal(err)
						}
					}
					checkPose(row.endX, row.endY, row.grounded)
					if row.tickContact {
						waitColdFireFrames(t, d, `execute if data entity @s {fall_distance:0.0d} run tellraw @s "web-tick-fall"`, "web-tick-fall")
					}
					checkLiveFallDistance(t, d, "after contact or clear travel", row.wantDistance)
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					if got := readPlayerSaveNBT(t, worldDir, row.name)["fall_distance"]; got != row.wantDistance {
						t.Fatalf("saved fall distance = %T(%v), want double %g", got, got, row.wantDistance)
					}
					if target == "mc-go" {
						relative := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(row.name))+".dat")
						data, err := os.ReadFile(filepath.Join(worldDir, relative))
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(readback, relative), data, 0o600); err != nil {
							t.Fatal(err)
						}
					}
					if !row.grounded {
						if webPos != "" {
							movingBorderReply(t, d.command("setblock "+webPos+" minecraft:air"), "commands.setblock.success")
						}
						if err := client.Move(row.endX, landingY, z, 0, 0, true); err != nil {
							t.Fatal(err)
						}
						checkPose(row.endX, landingY, true)
					}
					args := movingBorderReply(t, d.command("data get entity @s Health"), "commands.data.entity.query")
					want := fmt.Sprintf("%.1ff", row.wantHealth)
					if len(args) != 2 || playerRotationTextBB(args[1]) != want {
						t.Fatalf("live health after landing = %#v, want %s", args, want)
					}
					if row.grounded {
						args := movingBorderReply(t, d.command("data get entity @s spawn_extra_particles_on_fall"), "commands.data.entity.query")
						if len(args) != 2 || playerRotationTextBB(args[1]) != fmt.Sprintf("%db", row.wantParticles) {
							t.Fatalf("particle flag after landing = %#v, want %db", args, row.wantParticles)
						}
					}
					if checkVibration {
						d.step(d.age(), 8)
						args := movingBorderReply(t, d.command("data get block "+sensorPos+" last_vibration_frequency"), "commands.data.block.query")
						if len(args) != 4 || playerRotationTextBB(args[3]) != "2" {
							t.Fatalf("sculk sensor vibration = %#v, want ground contact frequency 2", args)
						}
					}
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					saved := readPlayerSaveNBT(t, worldDir, row.name)
					if saved["Health"] != row.wantHealth || saved["OnGround"] != int8(1) || saved["fall_distance"] != float64(0) {
						t.Fatalf("landing save has health=%v, ground=%v, distance=%v, want %g, grounded, zero",
							saved["Health"], saved["OnGround"], saved["fall_distance"], row.wantHealth)
					}
					if row.grounded && saved["spawn_extra_particles_on_fall"] != row.wantParticles {
						t.Fatalf("saved landing particle flag = %#v, want %db", saved["spawn_extra_particles_on_fall"], row.wantParticles)
					}
				})
			}
		}) {
			return
		}
	}
}
