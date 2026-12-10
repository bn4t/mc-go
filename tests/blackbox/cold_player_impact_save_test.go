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

const coldImpactKey = "current_explosion_impact_pos"

func TestColdPlayerImpactNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	cases := []struct {
		name       string
		input      any
		impact     any
		grace      int32
		health     float32
		keptImpact bool
	}{
		{"ImpactDefault", nil, nil, 1000, 17, false},
		{"ImpactAtFloor", coldImpactVector(-60), coldImpactVector(-60), 1000, 20, false},
		{"ImpactLight", coldImpactVector(-58.5), coldImpactVector(-58.5), 1000, 20, true},
		{"ImpactDamage", coldImpactVector(-55), coldImpactVector(-55), 1000, 18, false},
		{"ImpactExpired", coldImpactVector(-58.5), coldImpactVector(-58.5), 0, 20, false},
		{"ImpactNegative", coldImpactVector(-58.5), coldImpactVector(-58.5), -7, 20, true},
		{"ImpactFloatList", nbt.List{Elem: nbt.TagFloat, Items: []any{float32(3.25), float32(-58.5), float32(-5.5), float32(0)}}, coldImpactVector(-58.5), 1000, 20, true},
		{"ImpactByteArray", []byte{3, 198, 5}, coldImpactIntegerVector(), 1000, 20, true},
		{"ImpactIntArray", []int32{3, -58, 5}, coldImpactIntegerVector(), 1000, 20, true},
		{"ImpactLongArray", []int64{3, -58, 5}, coldImpactIntegerVector(), 1000, 20, true},
		{"ImpactTooShort", nbt.List{Elem: nbt.TagDouble, Items: []any{3.25, -58.5}}, nil, 1000, 17, false},
	}
	seed := filepath.Join(t.TempDir(), "world")
	var names []string
	for i, tc := range cases {
		names = append(names, tc.name)
		player := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(tc.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{float64(i) + .5, -58.0, .5}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeAdventure),
			"fall_distance":  float64(4),
			coldImpulseGrace: tc.grace,
		}
		if tc.input != nil {
			player[coldImpactKey] = tc.input
		}
		writeColdNativePlayer(t, seed, tc.name, player)
	}

	readbackWorld := filepath.Join(t.TempDir(), "world")
	cpWorld(t, seed, readbackWorld)
	for _, target := range []string{"vanilla", "mc-go", "vanilla-readback"} {
		if !t.Run(target, func(t *testing.T) {
			worldDir := readbackWorld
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
				address, stop := startVanillaInDir(t, jar, expiryPort(t),
					map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
					map[string]string{"ops.json": opsJSONFor(names...)}, filepath.Dir(worldDir))
				defer stop()
				addr = address
			}

			for i, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, tc.name)
					defer client.Close()
					d := movingBorderDriver{t: t, ctx: ctx, client: client}
					if i == 0 {
						movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
						movingBorderReply(t, d.command("scoreboard objectives add ImpactFall minecraft.custom:minecraft.fall_one_cm"), "commands.scoreboard.objectives.add.success")
					}
					pos := [3]float64{float64(i) + .5, -58, .5}
					checkFallSavePose(t, &d, "cold impact", pos, "if data entity @s {OnGround:0b,fall_distance:4.0d} "+coldImpactCondition(tc.impact))
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					if got := readPlayerSaveNBT(t, worldDir, tc.name)[coldImpactKey]; !reflect.DeepEqual(got, tc.impact) {
						t.Fatalf("airborne saved impact = %#v, want %#v", got, tc.impact)
					}
					if target == "mc-go" {
						path := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(tc.name))+".dat")
						data, err := os.ReadFile(filepath.Join(worldDir, path))
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(readbackWorld, path), data, 0o600); err != nil {
							t.Fatal(err)
						}
					}

					pos[1] = -60
					if err := client.Move(pos[0], pos[1], pos[2], 0, 0, true); err != nil {
						t.Fatal(err)
					}
					var afterImpact any
					if tc.keptImpact {
						afterImpact = tc.impact
					}
					pose := fmt.Sprintf("if score @s ImpactFall matches 600 if data entity @s {OnGround:1b,Health:%gf,fall_distance:0.0d} ", tc.health)
					checkFallSavePose(t, &d, "impact landing", pos, pose+coldImpactCondition(afterImpact))
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					saved := readPlayerSaveNBT(t, worldDir, tc.name)
					grace, ok := saved[coldImpulseGrace].(int32)
					wantGrace := int32(0)
					if tc.keptImpact {
						wantGrace = tc.grace
					}
					if !ok || (wantGrace > 0 && (grace <= 0 || grace > wantGrace)) || (wantGrace <= 0 && grace != wantGrace) {
						t.Fatalf("landing grace = %T(%v), want %d or its active countdown", saved[coldImpulseGrace], saved[coldImpulseGrace], wantGrace)
					}
					if !reflect.DeepEqual(saved[coldImpactKey], afterImpact) || saved["Health"] != tc.health || saved["fall_distance"] != float64(0) {
						t.Fatalf("landing saved health=%v fall=%v impact=%#v, want %g, zero and %#v", saved["Health"], saved["fall_distance"], saved[coldImpactKey], tc.health, afterImpact)
					}
				})
			}
		}) {
			return
		}
	}
}

func coldImpactVector(y float64) nbt.List {
	return nbt.List{Elem: nbt.TagDouble, Items: []any{3.25, y, -5.5}}
}

func coldImpactIntegerVector() nbt.List {
	return nbt.List{Elem: nbt.TagDouble, Items: []any{float64(3), float64(-58), float64(5)}}
}

func coldImpactCondition(impact any) string {
	if impact == nil {
		return "unless data entity @s " + coldImpactKey
	}
	items := impact.(nbt.List).Items
	return fmt.Sprintf("if data entity @s {%s:[%gd,%gd,%gd]}", coldImpactKey, items[0], items[1], items[2])
}
