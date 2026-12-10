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

func TestColdPlayerBerryFallDistanceNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const startX, airY, floorY, banked = 10.5, -57.5, -60.0, 4.25
	const clock = "BerryFallClock"
	cases := []struct {
		name                    string
		startY, endX, endY      float64
		bushX, bushY, age       int
		grounded, impact, retry bool
		fall                    float64
		health                  float32
		particles               int8
	}{
		{"BerryDry", airY, 14.5, -58.5, 0, 0, 0, false, false, false, 5.25, 20, 0},
		{"BerryYoungCross", airY, 14.5, -58.5, 12, -58, 0, false, false, false, 0, 20, 0},
		{"BerryYoungStill", airY, startX, airY, 10, -58, 0, false, false, false, 0, 20, 0},
		{"BerryHead", airY, 13.5, airY, 13, -56, 0, false, true, false, 0, 20, 0},
		{"BerryMatureCross", airY, 14.5, -58.5, 12, -58, 3, false, false, false, 0, 19, 0},
		{"BerryMatureStill", airY, startX, airY, 10, -58, 3, false, false, false, 0, 20, 0},
		{"BerryMatureY", airY, startX, -58.25, 10, -58, 3, false, false, false, 0, 20, 0},
		{"BerryMatureSmall", airY, 10.502, airY, 10, -58, 3, false, false, false, 0, 20, 0},
		{"BerryMatureStep", airY, 10.504, airY, 10, -58, 3, false, false, false, 0, 19, 0},
		{"BerryMatureRetry", airY, 10.504, airY, 10, -58, 3, false, false, true, 0, 18, 0},
		{"BerryLandAir", airY, 13.5, floorY, 0, 0, 0, true, false, false, 0, 17, 0},
		{"BerryLandRay", airY, 14.5, floorY, 12, -59, 0, true, false, false, 0, 20, 1},
		{"BerryLandLong", -55, 14.5, floorY, 12, -58, 0, true, false, false, 0, 18, 1},
		{"BerryLandHead", airY, 13.5, floorY, 13, -59, 0, true, false, false, 0, 17, 0},
		{"BerryLandImpact", airY, 13.5, floorY, 13, -59, 0, true, true, false, 0, 20, 0},
		{"BerryLandMature", airY, 14.5, floorY, 12, -59, 3, true, false, false, 0, 19, 1},
	}
	seed := filepath.Join(t.TempDir(), "world")
	goWorld := filepath.Join(t.TempDir(), "world")
	var names []string
	for i, row := range cases {
		names = append(names, row.name)
		pos := nbt.List{Elem: nbt.TagDouble, Items: []any{startX, row.startY, 8.5 + float64(i)*2}}
		saved := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            pos,
			"Health":         float32(20),
			"NoGravity":      int8(1),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  banked,
		}
		if row.grounded {
			saved["spawn_extra_particles_on_fall"] = int8(1)
		}
		if row.impact {
			saved[coldImpactKey] = pos
		}
		writeColdNativePlayer(t, seed, row.name, saved)
	}

	props := map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	files := map[string]string{"ops.json": opsJSONFor(names...)}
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
			cpWorld(t, filepath.Join(input, "players", "data"), filepath.Join(worldDir, "players", "data"))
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
					ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
					defer cancel()
					peer := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer peer.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: peer}
					z := 8.5 + float64(i)*2
					checkPose := func(x, y float64, grounded bool) {
						t.Helper()
						var ground byte
						if grounded {
							ground = 1
						}
						const marker = "berry-pose"
						cmd := fmt.Sprintf("execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:%db} run tellraw @s %q", x, y, z, ground, marker)
						waitColdFireFrames(t, d, cmd, marker)
					}
					checkResult := func(label string) {
						t.Helper()
						checkPose(row.endX, row.endY, row.grounded)
						checkLiveFallDistance(t, d, label, row.fall)
						args := movingBorderReply(t, d.command("data get entity @s Health"), "commands.data.entity.query")
						if len(args) != 2 || mobKBComponentTextBB(args[1]) != fmt.Sprintf("%.1ff", row.health) {
							t.Errorf("%s health = %v, want %.1ff", label, args, row.health)
						}
						if row.impact {
							movingBorderReply(t, d.command("data get entity @s "+coldImpactKey), "arguments.nbtpath.nothing_found")
						}
					}
					if target == "vanilla-readback" {
						checkResult("official readback")
						return
					}
					if i == 0 {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
						movingBorderReply(t, d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
					}
					waitColdFireFrames(t, d, `execute if score @s `+clock+` matches 1.. run tellraw @s "berry-clock-ready"`, "berry-clock-ready")
					age := d.age()
					frame := func() int32 {
						t.Helper()
						return readEndReturnInteger(t, d, "scoreboard players get @s "+clock, "commands.scoreboard.players.get.success")
					}
					waitFrames := func(n int32) {
						t.Helper()
						for until := frame() + n; frame() < until; {
							time.Sleep(10 * time.Millisecond)
						}
					}
					checkPose(startX, row.startY, false)
					checkLiveFallDistance(t, d, "cold input", banked)
					if row.impact {
						if got := windEntityDataVector(t, d, "@s", coldImpactKey); got != ([3]float64{startX, row.startY, z}) {
							t.Fatalf("cold impact at %v", got)
						}
					}
					if row.bushX != 0 {
						cell := fmt.Sprintf("%d %d %d minecraft:sweet_berry_bush[age=%d]", row.bushX, row.bushY, int(z), row.age)
						movingBorderReply(t, d.command("setblock "+cell), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell), "commands.execute.conditional.pass")
					}
					if row.endX != startX || row.endY != row.startY {
						if err := peer.Move(row.endX, row.endY, z, 0, 0, row.grounded); err != nil {
							t.Fatal(err)
						}
					}
					checkPose(row.endX, row.endY, row.grounded)
					if row.retry {
						waitColdFireFrames(t, d, `execute if data entity @s {Health:18.0f} run tellraw @s "thorn-retry"`, "thorn-retry")
					}
					for range 2 {
						sendChatWirePacket(t, peer, server.IDPlayClientTickEndSB, nil)
					}
					frames := int32(2)
					if row.retry {
						frames = 12
					}
					waitFrames(frames)
					checkResult("after contact or clear travel")
					d.expectAge(age)
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					saved := readPlayerSaveNBT(t, worldDir, row.name)
					if saved["fall_distance"] != row.fall || saved["Health"] != row.health || saved["spawn_extra_particles_on_fall"] != row.particles {
						t.Errorf("save fall distance %T(%v), health %v, particle flag %v, want %g, %g, %d",
							saved["fall_distance"], saved["fall_distance"], saved["Health"], saved["spawn_extra_particles_on_fall"], row.fall, row.health, row.particles)
					}
					if row.impact && saved[coldImpactKey] != nil {
						t.Errorf("saved expired impact: %v", saved[coldImpactKey])
					}
				})
			}
		}) {
			return
		}
	}
}
