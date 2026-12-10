//go:build blackbox

package blackbox

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestLiveWindImpulseNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	pos := [3]float64{8.5, -60, 8.5}
	impact := nbt.List{Elem: nbt.TagDouble, Items: []any{pos[0], pos[1], pos[2]}}
	const fresh, high, breeze, spectator = "WindFresh", "WindPrior", "WindBreezeOnly", "WindSpectator"
	names := []string{fresh, high, breeze, spectator}
	seed := filepath.Join(t.TempDir(), "world")
	for _, name := range names {
		grace := int32(0)
		if name == high {
			grace = 1000
		}
		mode := int32(server.GameModeSurvival)
		if name == spectator {
			mode = int32(server.GameModeSpectator)
		}
		writeColdNativePlayer(t, seed, name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(name)),
			"Pos":            impact,
			"Health":         float32(20),
			"playerGameType": mode,
			coldImpulseGrace: grace,
		})
	}

	readbackDir := t.TempDir()
	readbackData := filepath.Join(readbackDir, "world", "players", "data")
	if err := os.MkdirAll(readbackData, 0o700); err != nil {
		t.Fatal(err)
	}
	props := map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	files := map[string]string{"ops.json": opsJSONFor(names...)}
	for _, target := range []string{"vanilla", "mc-go"} {
		if !t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			cpWorld(t, seed, worldDir)
			var addr string
			if target == "mc-go" {
				s, address, closeGo := nativeSavePublicServer(t, worldDir)
				defer closeGo()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			} else {
				address, stop := startVanillaInDir(t, jar, expiryPort(t), props, files, dir)
				defer stop()
				addr = address
			}
			for _, name := range names {
				t.Run(name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, name)
					defer client.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: client}
					if name == fresh {
						movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
					}
					if err := client.Command("tp @s 8.5 -60 8.5 0 0"); err != nil {
						t.Fatal(err)
					}
					checkAnchorSync(t, "wind fixture", waitFractionalPlayerPosition(t, client, pos).Data, pos, 0, 0)
					if err := compactSaveFence(ctx, client, "wind-pose-ready", nil); err != nil {
						t.Fatal(err)
					}
					if name == breeze {
						burstWindAtPlayer(t, ctx, client, "breeze_wind_charge", 3, true)
						checkLiveWindImpulse(t, d, nil, 0, 0)
						return
					}
					if name == spectator {
						burstWindAtPlayer(t, ctx, client, "wind_charge", 1.2, false)
						checkLiveWindImpulse(t, d, nil, 0, 0)
						return
					}

					burstWindAtPlayer(t, ctx, client, "wind_charge", 1.2, true)
					if name == fresh {
						checkLiveWindImpulse(t, d, impact, 1, 40)
						burstWindAtPlayer(t, ctx, client, "breeze_wind_charge", 3, true)
						checkLiveWindImpulse(t, d, impact, 0, 0)
						if err := client.Move(pos[0], pos[1], pos[2], 0, 0, true); err != nil {
							t.Fatal(err)
						}
						waitColdFireFrames(t, d, "execute unless data entity @s "+coldImpactKey+" run tellraw @s \"expired-wind-cleared\"", "expired-wind-cleared")
						return
					}

					checkLiveWindImpulse(t, d, impact, 41, 1000)
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					file := readPlayerSaveNBT(t, worldDir, name)
					grace, ok := file[coldImpulseGrace].(int32)
					if !ok || grace <= 40 || grace > 1000 || !reflect.DeepEqual(file[coldImpactKey], impact) {
						t.Fatalf("saved wind grace=%#v impact=%#v", file[coldImpulseGrace], file[coldImpactKey])
					}
					if target == "mc-go" {
						base := server.DashUUID(server.OfflineUUID(name)) + ".dat"
						data, err := os.ReadFile(filepath.Join(worldDir, "players", "data", base))
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(readbackData, base), data, 0o600); err != nil {
							t.Fatal(err)
						}
					}

					if err := client.Move(pos[0], -56, pos[2], 0, 0, false); err != nil {
						t.Fatal(err)
					}
					waitColdFireFrames(t, d, `execute positioned 8.5 -56 8.5 if entity @s[distance=..0.001] run tellraw @s "wind-apex"`, "wind-apex")
					if err := client.Move(pos[0], pos[1], pos[2], 0, 0, true); err != nil {
						t.Fatal(err)
					}
					waitColdFireFrames(t, d, `execute positioned 8.5 -60 8.5 if entity @s[distance=..0.001] if data entity @s {OnGround:1b,Health:20.0f} unless data entity @s `+coldImpactKey+` run tellraw @s "wind-landed"`, "wind-landed")
					checkLiveWindImpulse(t, d, nil, 0, 0)
				})
			}
		}) {
			return
		}
	}
	t.Run("vanilla-readback", func(t *testing.T) {
		addr, stop := startVanillaInDir(t, jar, expiryPort(t), props, files, readbackDir)
		defer stop()
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, 776, high)
		defer client.Close()
		d := &movingBorderDriver{t: t, ctx: ctx, client: client}
		checkLiveWindImpulse(t, d, impact, 41, 1000)
	})
}

func burstWindAtPlayer(t *testing.T, ctx context.Context, client *conformance.PlayClient, charge string, radius float32, knockback bool) {
	t.Helper()
	if err := client.Command("summon minecraft:" + charge + " 8.5 -60.2 8.5 {Motion:[0d,-0.2d,0d]}"); err != nil {
		t.Fatal(err)
	}
	p, err := client.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == 0x24 })
	if err != nil {
		t.Fatalf("%s burst: %v", charge, err)
	}
	burst := decodeExplode(t, p.Data)
	if burst.radius != radius || burst.hasKB != knockback || (knockback && burst.kb[1] <= 0) {
		t.Fatalf("%s explosion radius=%g knockback=%v %v", charge, burst.radius, burst.hasKB, burst.kb)
	}
}

func checkLiveWindImpulse(t *testing.T, d *movingBorderDriver, impact any, low, high int32) {
	t.Helper()
	args := movingBorderReply(t, d.command("data get entity @s "+coldImpulseGrace), "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatalf("unexpected grace receipt %#v", args)
	}
	grace, err := strconv.ParseInt(playerRotationTextBB(args[1]), 10, 32)
	if err != nil || grace < int64(low) || grace > int64(high) {
		t.Fatalf("live wind grace %s, want %d..%d", playerRotationTextBB(args[1]), low, high)
	}
	waitColdFireFrames(t, d, "execute "+coldImpactCondition(impact)+" run tellraw @s \"live-wind-impact\"", "live-wind-impact")
}
