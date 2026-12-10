//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdPlayerWaterFallDistanceNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const startX, ordinaryY, highY, floorY = 10.5, -57.5, -55.0, -60.0
	const banked = 4.25
	const clock = "WaterFallFrames"
	type move struct {
		x, y     float64
		grounded bool
		distance float64
	}
	cases := []struct {
		name      string
		startY    float64
		cellX     int
		cellY     int
		block     string
		moves     []move
		health    float32
		particles int8
	}{
		{"FallDryExit", ordinaryY, 0, 0, "", []move{{13.5, ordinaryY, false, 4.25}, {14.5, -58.5, false, 5.25}, {15.5, -59, false, 5.75}}, 20, 0},
		{"FallWetExit", ordinaryY, 13, -58, "water", []move{{13.5, ordinaryY, false, 0}, {14.5, -58.5, false, 0}, {15.5, -59, false, .5}}, 20, 0},
		{"FallWetStill", ordinaryY, 10, -58, "water", []move{{startX, ordinaryY, false, 0}}, 20, 0},
		{"FallWetShallow", ordinaryY, 13, -58, "water[level=7]", []move{{13.5, ordinaryY, false, 4.25}}, 20, 0},
		{"FallWetSign", ordinaryY, 13, -60, "oak_sign[waterlogged=true]", []move{{13.5, -59.5, false, 0}}, 20, 0},
		{"FallWetInRay", ordinaryY, 18, -58, "water", []move{{20.4, ordinaryY, false, 0}}, 20, 0},
		{"FallWetPastRay", ordinaryY, 19, -58, "water", []move{{20.4, ordinaryY, false, 4.25}}, 20, 0},
		{"FallWetSide", ordinaryY, 19, -58, "water", []move{{20.125, ordinaryY, false, 0}}, 20, 0},
		{"FallWetDrop", ordinaryY, 12, -58, "water", []move{{14.5, -58.5, false, 1}}, 20, 0},
		{"FallWetDryLand", highY, 12, -58, "water", []move{{14.5, floorY, true, 0}}, 18, 1},
		{"FallWetFeet", ordinaryY, 13, -60, "water", []move{{13.5, floorY, true, 0}}, 20, 1},
		{"FallWetHead", ordinaryY, 13, -59, "water", []move{{13.5, floorY, true, 0}}, 20, 0},
		{"FallDryLand", highY, 0, 0, "", []move{{14.5, floorY, true, 0}}, 14, 0},
	}
	seed := filepath.Join(t.TempDir(), "world")
	readback := filepath.Join(t.TempDir(), "world")
	if err := os.MkdirAll(filepath.Join(readback, "players", "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	var names []string
	for i, row := range cases {
		names = append(names, row.name)
		saved := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{startX, row.startY, 8.5 + float64(i)*2}},
			"Health":         float32(20),
			"NoGravity":      int8(1),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  banked,
		}
		if row.moves[len(row.moves)-1].grounded {
			saved["spawn_extra_particles_on_fall"] = int8(1)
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
					ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer client.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: client}
					z := 8.5 + float64(i)*2
					last := row.moves[len(row.moves)-1]
					checkPose := func(m move) {
						t.Helper()
						var ground byte
						if m.grounded {
							ground = 1
						}
						const token = "water-fall-pose"
						cmd := fmt.Sprintf("execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:%db} run tellraw @s %q",
							m.x, m.y, z, ground, token)
						deadline := time.Now().Add(5 * time.Second)
						for time.Now().Before(deadline) {
							if slices.ContainsFunc(d.command(cmd), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
								return
							}
							time.Sleep(10 * time.Millisecond)
						}
						got := windEntityDataVector(t, d, "@s", "Pos")
						args := movingBorderReply(t, d.command("data get entity @s OnGround"), "commands.data.entity.query")
						t.Fatalf("pose=%v ground=%#v, want [%g %g %g] ground=%db", got, args, m.x, m.y, z, ground)
					}
					if target == "vanilla-readback" {
						checkPose(last)
						checkLiveFallDistance(t, d, "official readback", last.distance)
						return
					}
					if i == 0 {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
						movingBorderReply(t, d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
					}
					waitColdFireFrames(t, d, `execute if score @s `+clock+` matches 1.. run tellraw @s "water-clock-ready"`, "water-clock-ready")
					age := d.age()
					frame := func() int32 {
						t.Helper()
						return readEndReturnInteger(t, d, "scoreboard players get @s "+clock, "commands.scoreboard.players.get.success")
					}
					initial := move{x: startX, y: row.startY, distance: banked}
					checkPose(initial)
					checkLiveFallDistance(t, d, "cold input", initial.distance)
					if row.block != "" {
						cell := fmt.Sprintf("%d %d %d", row.cellX, row.cellY, int(z))
						movingBorderReply(t, d.command("setblock "+cell+" minecraft:"+row.block), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell+" minecraft:"+row.block), "commands.execute.conditional.pass")
					}
					prev := initial
					for j, m := range row.moves {
						if m.x != prev.x || m.y != prev.y || m.grounded != prev.grounded {
							if err := client.Move(m.x, m.y, z, 0, 0, m.grounded); err != nil {
								t.Fatal(err)
							}
						}
						checkPose(m)
						until := frame() + 2
						for frame() < until {
							time.Sleep(10 * time.Millisecond)
						}
						checkLiveFallDistance(t, d, fmt.Sprintf("water phase %d", j+1), m.distance)
						prev = m
					}
					d.expectAge(age)
					args := movingBorderReply(t, d.command("data get entity @s Health"), "commands.data.entity.query")
					wantHealth := fmt.Sprintf("%.1ff", row.health)
					if len(args) != 2 || playerRotationTextBB(args[1]) != wantHealth {
						t.Fatalf("live health = %#v, want %s", args, wantHealth)
					}
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					saved := readPlayerSaveNBT(t, worldDir, row.name)
					if saved["fall_distance"] != last.distance || saved["Health"] != row.health ||
						saved["spawn_extra_particles_on_fall"] != row.particles {
						t.Fatalf("saved fall distance=%v, health=%v, particles=%v; want %g, %g, %db",
							saved["fall_distance"], saved["Health"], saved["spawn_extra_particles_on_fall"], last.distance, row.health, row.particles)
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
