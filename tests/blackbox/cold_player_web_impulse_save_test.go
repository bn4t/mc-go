//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdPlayerWebImpulseNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const webZ = 8
	const startX, y, z = 10.5, -57.5, webZ + 0.5
	start := [3]float64{startX, y, z}
	impact := nbt.List{Elem: nbt.TagDouble, Items: []any{startX, y, z}}
	cases := []struct {
		name       string
		endX       float64
		webX, webY int
		mode       int32
		grace      int32
		cleared    bool
	}{
		{"WebImpactAir", 13.5, 0, 0, server.GameModeSurvival, 0, false},
		{"WebImpactFeet", 13.5, 13, -58, server.GameModeSurvival, 0, true},
		{"WebImpactHead", 13.5, 13, -56, server.GameModeSurvival, 0, true},
		{"WebImpactCross", 14.5, 12, -58, server.GameModeSurvival, 0, true},
		{"WebImpactSpec", 13.5, 13, -58, server.GameModeSpectator, 0, true},
		{"WebImpactActive", 13.5, 13, -58, server.GameModeSurvival, 1000, false},
		{"WebImpactNeg", 13.5, 13, -58, server.GameModeSurvival, -7, false},
		{"WebImpactStill", startX, 10, -58, server.GameModeSurvival, 0, true},
	}
	seed := filepath.Join(t.TempDir(), "world")
	readback := filepath.Join(t.TempDir(), "world")
	if err := os.MkdirAll(filepath.Join(readback, "players", "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, row := range cases {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            impact,
			"Health":         float32(20),
			"playerGameType": row.mode,
			coldImpactKey:    impact,
			coldImpulseGrace: row.grace,
		})
	}
	props := map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	files := map[string]string{"ops.json": opsJSONFor(names...)}
	for _, target := range []string{"vanilla", "mc-go", "vanilla-readback"} {
		t.Run(target, func(t *testing.T) {
			worldDir := readback
			if target != "vanilla-readback" {
				worldDir = filepath.Join(t.TempDir(), "world")
				cpWorld(t, seed, worldDir)
			}
			var addr string
			if target == "mc-go" {
				s, address, closeGo := nativeSavePublicServer(t, worldDir)
				defer closeGo()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			} else {
				address, stop := startVanillaInDir(t, jar, expiryPort(t), props, files, filepath.Dir(worldDir))
				defer stop()
				addr = address
			}
			for _, row := range cases {
				t.Run(row.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer client.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: client}
					end := [3]float64{row.endX, y, z}
					assertPos := func(pos [3]float64) {
						t.Helper()
						command := fmt.Sprintf(`execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:0b} run tellraw @s "web-airborne"`, pos[0], pos[1], pos[2])
						waitColdFireFrames(t, d, command, "web-airborne")
					}
					assertImpact := func(cleared bool) {
						t.Helper()
						if cleared {
							movingBorderReply(t, d.command("data get entity @s "+coldImpactKey), "arguments.nbtpath.nothing_found")
						} else if got := windEntityDataVector(t, d, "@s", coldImpactKey); got != start {
							t.Fatalf("live impact=%v, want %v", got, start)
						}
					}
					if target == "vanilla-readback" {
						assertPos(end)
						assertImpact(row.cleared)
						return
					}
					assertPos(start)
					assertImpact(false)
					var webPos string
					if row.webX != 0 {
						webPos = fmt.Sprintf("%d %d %d", row.webX, row.webY, webZ)
						movingBorderReply(t, d.command("setblock "+webPos+" minecraft:cobweb"), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+webPos+" minecraft:cobweb"), "commands.execute.conditional.pass")
					}
					if start != end {
						if err := client.Move(end[0], end[1], end[2], 0, 0, false); err != nil {
							t.Fatal(err)
						}
					}
					assertPos(end)
					if start == end {
						waitColdFireFrames(t, d, `execute unless data entity @s `+coldImpactKey+` run tellraw @s "web-stationary-reset"`, "web-stationary-reset")
					}
					assertImpact(row.cleared)
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					saved := readPlayerSaveNBT(t, worldDir, row.name)
					var wantImpact any = impact
					if row.cleared {
						wantImpact = nil
					}
					if !reflect.DeepEqual(saved[coldImpactKey], wantImpact) {
						t.Fatalf("saved impact=%#v, want %#v", saved[coldImpactKey], wantImpact)
					}
					if gotGrace, ok := saved[coldImpulseGrace].(int32); !ok || (row.grace <= 0 && gotGrace != row.grace) || (row.grace > 0 && (gotGrace <= 0 || gotGrace > row.grace)) {
						t.Fatalf("saved grace=%#v, want %d or its active countdown", saved[coldImpulseGrace], row.grace)
					}
					if target == "mc-go" {
						path := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(row.name))+".dat")
						data, err := os.ReadFile(filepath.Join(worldDir, path))
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(readback, path), data, 0o600); err != nil {
							t.Fatal(err)
						}
					}
					if webPos != "" {
						movingBorderReply(t, d.command("setblock "+webPos+" minecraft:air"), "commands.setblock.success")
					}
				})
			}
		})
	}
}
