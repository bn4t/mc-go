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

func TestColdPlayerHoneySlideNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader, startY, banked = "HoneyWatch", -57.5, 4.25
	const drag = float64(float32(.98))
	const slideSpeed = -.13 * drag
	const sticky = "minecraft:adventure/honey_block_slide"
	rows := []struct {
		name      string
		x, endY   float64
		phase     int64
		noGravity bool
		slides    bool
		distance  float64
	}{
		{"HoneySlideOn", 10.745, startY, 0, false, true, 0},
		{"HoneySlideOff", 10.745, startY, 1, false, true, 0},
		{"HoneyOutside", 10.65, startY, 0, false, false, banked},
		{"HoneyStill", 10.745, startY, 0, true, false, banked},
		{"HoneyPacket", 10.745, -58, 0, true, false, 4.75},
	}
	names := []string{loader}
	seed := filepath.Join(t.TempDir(), "world")
	goWorld := filepath.Join(t.TempDir(), "world")
	for i, row := range rows {
		names = append(names, row.name)
		position := nbt.List{Elem: nbt.TagDouble, Items: []any{row.x, startY, 8.5 + float64(i)*2}}
		saved := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            position,
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  banked,
			coldImpactKey:    position,
		}
		if row.noGravity {
			saved["NoGravity"] = int8(1)
		}
		writeColdNativePlayer(t, seed, row.name, saved)
	}

	for _, target := range []string{"vanilla", "mc-go", "vanilla-readback"} {
		if !t.Run(target, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			input := seed
			switch target {
			case "mc-go":
				worldDir = goWorld
			case "vanilla-readback":
				input = goWorld
			}
			cpWorld(t, filepath.Join(input, "players"), filepath.Join(worldDir, "players"))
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
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
			defer cancel()
			watch := compactSaveOpen(t, ctx, addr, 776, loader)
			defer watch.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: watch}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")
			for i, row := range rows {
				t.Run(row.name, func(t *testing.T) {
					z := 8.5 + float64(i)*2
					age := d.age()
					if target != "vanilla-readback" {
						if delta := int((row.phase - age%20 + 20) % 20); delta != 0 {
							d.step(age, delta)
							age += int64(delta)
						}
						cell := fmt.Sprintf("11 -58 %d minecraft:honey_block", int(z))
						movingBorderReply(t, d.command("setblock "+cell), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell), "commands.execute.conditional.pass")
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					p := &movingBorderDriver{t: t, ctx: ctx, client: actor}
					if target != "vanilla-readback" && row.endY != startY {
						if err := actor.Move(row.x, row.endY, z, 0, 0, false); err != nil {
							t.Fatal(err)
						}
					}
					position := [3]float64{row.x, row.endY, z}
					if target == "vanilla-readback" {
						const marker = "honey-slide-pose"
						command := fmt.Sprintf("execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:0b} run tellraw @s %q", row.x, row.endY, z, marker)
						waitColdFireFrames(t, p, command, marker)
					} else {
						clock := coldMotionClock{holder: row.name}
						for _, p := range actor.InitialPackets() {
							clock.score(t, p)
						}
						var tx int32
						query := func() (int32, [3]float64, float64) {
							t.Helper()
							tx++
							return queryStuckTravelMotion(t, ctx, actor, &clock, tx)
						}
						sample := func() (int32, float64) {
							t.Helper()
							frame, pose, vy := query()
							if pose != position {
								t.Fatalf("frame %d pose %v, want %v", frame, pose, position)
							}
							return frame, vy
						}
						frame, pose, velocity := query()
						for limit := frame + 6; pose != position && frame < limit; {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, pose, velocity = query()
						}
						if pose != position {
							t.Fatalf("accepted pose %v, want %v", pose, position)
						}
						if row.slides {
							for velocity != slideSpeed && frame < 30 {
								waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
								frame, velocity = sample()
							}
							if velocity != slideSpeed {
								t.Errorf("slide motion at frame %d = %g, want %g", frame, velocity, slideSpeed)
							}
						}
						anchor, last, expected := frame, frame, velocity
						if row.slides {
							expected = slideSpeed
						} else if row.noGravity {
							expected = 0
						}
						for frame < anchor+7 {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, velocity = sample()
							if !row.slides && !row.noGravity {
								for tick := last; tick < frame; tick++ {
									expected = (expected - .08) * drag
								}
							}
							if math.Float64bits(velocity) != math.Float64bits(expected) {
								t.Fatalf("frame %d velocity %g, want %g", frame, velocity, expected)
							}
							last = frame
						}
					}
					checkLiveFallDistance(t, p, target, row.distance)
					if got := windEntityDataVector(t, p, "@s", coldImpactKey); got != ([3]float64{row.x, startY, z}) {
						t.Errorf("impact point %v, want the cold coordinates", got)
					}
					operator := "unless"
					if row.slides && row.phase == 0 {
						operator = "if"
					}
					const advMarker = "honey-slide-progression"
					command := fmt.Sprintf("execute %s entity @s[advancements={%s=true}] run tellraw @s %q", operator, sticky, advMarker)
					waitColdFireFrames(t, p, command, advMarker)
					d.expectAge(age)
					if target != "vanilla-readback" {
						movingBorderReply(t, p.command("save-all flush"), "commands.save.success")
						if value := readPlayerSaveNBT(t, worldDir, row.name)["fall_distance"]; value != row.distance {
							t.Errorf("saved fall distance = %T(%v), want double %g", value, value, row.distance)
						}
					}
				})
			}
		}) {
			return
		}
	}
}
