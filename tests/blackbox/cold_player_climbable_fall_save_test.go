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

func TestColdPlayerClimbableFallDistanceNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const startX, normalY, floorY, banked = 10.5, -57.5, -60.0, 4.25
	const clock = "ClimbFallClock"
	const vine = "vine[south=true]"
	const trapdoor = "oak_trapdoor[facing=west,half=bottom,"
	cases := []struct {
		name                string
		startY, endX, endY  float64
		blockX, blockY      int
		block, ladderFacing string
		grounded            bool
		distance            float64
		health              float32
	}{
		{"FallClimbClear", normalY, 13.5, normalY, 0, 0, "", "", false, banked, 20},
		{"FallVineFeet", normalY, 13.5, normalY, 13, -58, vine, "", false, 0, 20},
		{"FallVineHead", normalY, 13.5, normalY, 13, -56, vine, "", false, banked, 20},
		{"FallVineStill", normalY, startX, normalY, 10, -58, vine, "", false, 0, 20},
		{"FallVineShort", normalY, 11.25, normalY, 11, -58, vine, "", false, 0, 20},
		{"FallVineCross", normalY, 14.5, -58.5, 12, -58, vine, "", false, 1, 20},
		{"FallTrapMatch", normalY, 13.5, normalY, 13, -58, trapdoor + "open=true]", "west", false, 0, 20},
		{"FallTrapMismatch", normalY, 13.5, normalY, 13, -58, trapdoor + "open=true]", "east", false, banked, 20},
		{"FallTrapClosed", normalY, 13.5, normalY, 13, -58, trapdoor + "open=false]", "west", false, banked, 20},
		{"FallVineLand", -55, 14.5, floorY, 12, -58, vine, "", true, 0, 18},
	}
	seed := filepath.Join(t.TempDir(), "world")
	readback := filepath.Join(t.TempDir(), "world")
	if err := os.MkdirAll(filepath.Join(readback, "players", "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	var names []string
	for i, row := range cases {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{startX, row.startY, 8.5 + float64(i)*2}},
			"Health":         float32(20),
			"NoGravity":      int8(1),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  banked,
		})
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
					ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer client.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: client}
					z := 8.5 + float64(i)*2
					checkPose := func(x, y float64, grounded bool, health float32) {
						t.Helper()
						var ground byte
						if grounded {
							ground = 1
						}
						cmd := fmt.Sprintf("execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:%db,Health:%gf} run tellraw @s %q",
							x, y, z, ground, health, "climb-fall-pose")
						waitColdFireFrames(t, d, cmd, "climb-fall-pose")
					}
					if target == "vanilla-readback" {
						checkPose(row.endX, row.endY, row.grounded, row.health)
						checkLiveFallDistance(t, d, "official readback", row.distance)
						return
					}
					if i == 0 {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
						movingBorderReply(t, d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
					}
					waitColdFireFrames(t, d, `execute if score @s `+clock+` matches 1.. run tellraw @s "climb-clock-ready"`, "climb-clock-ready")
					age := d.age()
					frame := func() int32 {
						t.Helper()
						return readEndReturnInteger(t, d, "scoreboard players get @s "+clock, "commands.scoreboard.players.get.success")
					}
					checkPose(startX, row.startY, false, 20)
					checkLiveFallDistance(t, d, "cold input", banked)
					place := func(x, y int, state string) {
						t.Helper()
						cell := fmt.Sprintf("%d %d %d", x, y, int(z))
						movingBorderReply(t, d.command("setblock "+cell+" minecraft:"+state), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell+" minecraft:"+state), "commands.execute.conditional.pass")
					}
					if row.ladderFacing != "" {
						place(row.blockX-1, row.blockY-1, "stone")
						place(row.blockX+1, row.blockY-1, "stone")
						place(row.blockX, row.blockY-1, "ladder[facing="+row.ladderFacing+"]")
					}
					if row.block != "" {
						place(row.blockX, row.blockY, row.block)
					}
					if row.endX != startX || row.endY != row.startY {
						if err := client.Move(row.endX, row.endY, z, 0, 0, row.grounded); err != nil {
							t.Fatal(err)
						}
					}
					checkPose(row.endX, row.endY, row.grounded, row.health)
					until := frame() + 2
					for frame() < until {
						time.Sleep(10 * time.Millisecond)
					}
					checkLiveFallDistance(t, d, "after travel or contact", row.distance)
					d.expectAge(age)
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					saved := readPlayerSaveNBT(t, worldDir, row.name)
					if saved["fall_distance"] != row.distance || saved["Health"] != row.health {
						t.Fatalf("save has fall distance %T(%v), health %v, want double %g and health %g",
							saved["fall_distance"], saved["fall_distance"], saved["Health"], row.distance, row.health)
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
				})
			}
		}) {
			return
		}
	}
}
