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

func TestColdPlayerPowderFallDistanceNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const x, y, clock = 10.5, -57.5, "PowderFallClock"
	rows := []struct {
		name             string
		bank, endX, endY float64
		blockX, blockY   int
		distance         float64
	}{
		{"PowderDryFall", 4.25, 14.5, -58.5, 0, 0, 5.25},
		{"PowderCrossFall", 1.25, 14.5, -58.5, 12, -58, 2.25},
		{"PowderStillFall", 4.25, x, y, 10, -58, 0},
		{"PowderHeadFall", 4.25, x, y, 10, -56, 4.25},
		{"PowderEntryFall", 1.25, 13.5, y, 13, -58, 0},
	}
	seed := filepath.Join(t.TempDir(), "world")
	var names []string
	for i, row := range rows {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion": int32(world.DataVersion26_2), "Dimension": "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{x, y, 8.5 + float64(i)*2}},
			"Health":         float32(20),
			"NoGravity":      int8(1),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  row.bank,
		})
	}
	goWorld := filepath.Join(t.TempDir(), "world")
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
			addr := startPowderFallEndpoint(t, target, jar, worldDir, names)
			for i, row := range rows {
				t.Run(row.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer client.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: client}
					z := 8.5 + float64(i)*2
					checkPose := func(x, y float64) {
						t.Helper()
						const marker = "powder-fall-pose"
						command := fmt.Sprintf("execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:0b,Health:20.0f} run tellraw @s %q", x, y, z, marker)
						waitColdFireFrames(t, d, command, marker)
					}
					if target == "vanilla-readback" {
						checkPose(row.endX, row.endY)
						checkLiveFallDistance(t, d, "official readback", row.distance)
						return
					}
					if i == 0 {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
					}
					waitColdFireFrames(t, d, `execute if score @s `+clock+` matches 1.. run tellraw @s "powder-clock-ready"`, "powder-clock-ready")
					age := d.age()
					checkPose(x, y)
					checkLiveFallDistance(t, d, "cold input", row.bank)
					if row.blockX != 0 {
						placePowderFallBlock(t, d, row.blockX, row.blockY, int(z))
					}
					if row.endX != x || row.endY != y {
						if err := client.Move(row.endX, row.endY, z, 0, 0, false); err != nil {
							t.Fatal(err)
						}
					}
					checkPose(row.endX, row.endY)
					frame := func() int32 {
						t.Helper()
						return readEndReturnInteger(t, d, "scoreboard players get @s "+clock, "commands.scoreboard.players.get.success")
					}
					for until := frame() + 3; frame() < until; {
						time.Sleep(10 * time.Millisecond)
					}
					checkLiveFallDistance(t, d, "after player contact", row.distance)
					d.expectAge(age)
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					if got := readPlayerSaveNBT(t, worldDir, row.name)["fall_distance"]; got != row.distance {
						t.Errorf("saved fall distance = %T(%v), want double %g", got, got, row.distance)
					}
				})
			}
		}) {
			return
		}
	}
}

func TestPlayerPowderFallMotionParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader, blockX, x = "PowderWatch", 10, 10.5
	const gravity, drag = .08, float64(float32(.98))
	const resetY = -gravity * drag
	const afterReset = (resetY - gravity) * drag
	rows := []struct {
		name      string
		y, z      float64
		blockY    int
		wantsFall float64
	}{
		{"PowderMotionAir", -57.5, 8.5, 0, 1.25},
		{"PowderMotionHi", -57.015625, 10.5, -58, 0},
		{"PowderMotionMid", -57.5, 12.5, -58, 1.25},
		{"PowderMotionGap", -57.5, 14.5, -59, 0},
	}
	seed := filepath.Join(t.TempDir(), "world")
	names := []string{loader}
	for _, row := range rows {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion": int32(world.DataVersion26_2), "Dimension": "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{x, row.y, row.z}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  1.25,
		})
	}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			cpWorld(t, seed, worldDir)
			addr := startPowderFallEndpoint(t, target, jar, worldDir, names)
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			watch := compactSaveOpen(t, ctx, addr, 776, loader)
			defer watch.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: watch}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")
			for _, row := range rows {
				t.Run(row.name, func(t *testing.T) {
					atFeet := row.wantsFall == 0 && row.blockY == -58
					if atFeet {
						placePowderFallBlock(t, d, blockX, row.blockY, int(row.z))
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, p := range actor.InitialPackets() {
						clock.score(t, p)
					}
					var tx int32
					sample := func() (int32, float64) {
						t.Helper()
						tx++
						frame, pose, vy := queryStuckTravelMotion(t, ctx, actor, &clock, tx)
						if pose != ([3]float64{x, row.y, row.z}) {
							t.Fatalf("frame %d pose %v, want fixed feet at %v", frame, pose, [3]float64{x, row.y, row.z})
						}
						return frame, vy
					}
					frame, vy := sample()
					if !atFeet {
						for vy > -.6 && frame < 22 {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, vy = sample()
						}
						if vy > -.6 || vy < -.85 {
							t.Fatalf("frame %d expected descent through the middle cell, motion %g", frame, vy)
						}
					}
					anchor, want, stuck := frame, vy, false
					if row.blockY != 0 && !atFeet {
						placePowderFallBlock(t, d, blockX, row.blockY, int(row.z))
					}
					if row.wantsFall == 0 {
						expected := resetY
						stuck = atFeet
						if !stuck {
							// Once gravity advances a reset, the scaled move was
							// too small to reenter the powder below the feet.
							expected = afterReset
						}
						frame, vy = sample()
						for vy != expected && frame < anchor+20 {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, vy = sample()
						}
						if vy != expected {
							t.Fatalf("motion did not reach %g after contact, got %g at frame %d", expected, vy, frame)
						}
						anchor, want = frame, expected
					}
					last := anchor
					for frame < anchor+14 {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						frame, vy = sample()
						for ; last < frame; last++ {
							delta := want
							if stuck {
								delta *= 1.5
								want = 0
							}
							stuck = row.blockY != 0 && math.Floor(row.y+delta) == float64(row.blockY)
							want = (want - gravity) * drag
						}
						if math.Float64bits(vy) != math.Float64bits(want) {
							t.Fatalf("frame %d motion %g, want %g", frame, vy, want)
						}
					}
					checkLiveFallDistance(t, &movingBorderDriver{t: t, ctx: ctx, client: actor}, "after measured descent", row.wantsFall)
				})
			}
			d.expectAge(age)
		})
	}
}

func startPowderFallEndpoint(t *testing.T, target, jar, worldDir string, names []string) string {
	t.Helper()
	if target == "mc-go" {
		s, addr, stop := nativeSavePublicServer(t, worldDir)
		t.Cleanup(stop)
		for _, name := range names {
			s.SetOpLevel(name, 4)
		}
		return addr
	}
	addr, stop := startVanillaInDir(t, jar, expiryPort(t),
		map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
		map[string]string{"ops.json": opsJSONFor(names...)}, filepath.Dir(worldDir))
	t.Cleanup(stop)
	return addr
}

func placePowderFallBlock(t *testing.T, d *movingBorderDriver, x, y, z int) {
	t.Helper()
	block := fmt.Sprintf("%d %d %d minecraft:powder_snow", x, y, z)
	movingBorderReply(t, d.command("setblock "+block), "commands.setblock.success")
	movingBorderReply(t, d.command("execute if block "+block), "commands.execute.conditional.pass")
}
