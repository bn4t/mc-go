//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdPlayerLavaFallDistanceNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const startX, startY, banked = 10.5, -57.5, 4.25
	const clock = "LavaFallFrames"
	const storage = "lava_fall:probe"
	cases := []struct {
		name                  string
		endX                  float64
		blockX, blockY        int
		block                 string
		overlap, hurt, resist bool
	}{
		{"LavaFallAir", 13.5, 0, 0, "", false, false, false},
		{"LavaFallFeet", 13.5, 13, -58, "lava", true, true, false},
		{"LavaFallHead", 13.5, 13, -56, "lava", true, true, false},
		{"LavaFallShallow", 13.5, 13, -58, "lava[level=7]", false, false, false},
		{"LavaFallResist", 13.5, 13, -58, "lava", true, false, true},
		{"LavaFallCross", 14.5, 12, -58, "lava", false, true, false},
	}
	seed := filepath.Join(t.TempDir(), "world")
	pack := filepath.Join(seed, "datapacks", "lava_fall")
	for name, contents := range map[string]string{
		"pack.mcmeta": `{"pack":{"description":"Lava fall probe","min_format":107,"max_format":107}}`,
		"data/lava_fall/function/snapshot.mcfunction": "execute store result storage " + storage + " frame int 1 run scoreboard players get @s " + clock + "\n" +
			"data modify storage " + storage + " distance set from entity @s fall_distance\n",
	} {
		path := filepath.Join(pack, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var names []string
	for i, row := range cases {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{startX, startY, 8.5 + float64(i)*2}},
			"Health":         float32(20),
			"NoGravity":      int8(1),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  banked,
		})
	}
	props := map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	files := map[string]string{"ops.json": opsJSONFor(names...)}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			cpWorld(t, seed, worldDir)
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
					if i == 0 {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
						movingBorderReply(t, d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
					}
					waitColdFireFrames(t, d, `execute if score @s `+clock+` matches 1.. run tellraw @s "lava-clock-ready"`, "lava-clock-ready")
					age := d.age()
					frame := func() int32 {
						t.Helper()
						return readEndReturnInteger(t, d, "scoreboard players get @s "+clock, "commands.scoreboard.players.get.success")
					}
					waitFrames := func(count int32) {
						t.Helper()
						until := frame() + count
						for frame() < until {
							time.Sleep(10 * time.Millisecond)
						}
					}
					sample := func() (int32, float64) {
						t.Helper()
						d.command("function lava_fall:snapshot")
						at := readEndReturnInteger(t, d, "data get storage "+storage+" frame", "commands.data.storage.query")
						args := movingBorderReply(t, d.command("data get storage "+storage+" distance"), "commands.data.storage.query")
						if len(args) != 2 {
							t.Fatalf("unexpected distance reply %#v", args)
						}
						number, ok := strings.CutSuffix(playerRotationTextBB(args[1]), "d")
						value, err := strconv.ParseFloat(number, 64)
						if !ok || err != nil {
							t.Fatalf("unexpected double distance %#v", args[1])
						}
						return at, value
					}
					health := func() float64 {
						t.Helper()
						args := movingBorderReply(t, d.command("data get entity @s Health"), "commands.data.entity.query")
						if len(args) != 2 {
							t.Fatalf("unexpected health reply %#v", args)
						}
						number, ok := strings.CutSuffix(playerRotationTextBB(args[1]), "f")
						value, err := strconv.ParseFloat(number, 64)
						if !ok || err != nil {
							t.Fatalf("unexpected float health %#v", args[1])
						}
						return value
					}
					checkPose := func(x float64) {
						t.Helper()
						cmd := fmt.Sprintf("execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:0b} run tellraw @s %q",
							x, startY, z, "lava-fall-pose")
						waitColdFireFrames(t, d, cmd, "lava-fall-pose")
					}
					checkPose(startX)
					checkLiveFallDistance(t, d, "cold input", banked)
					if row.resist {
						movingBorderReply(t, d.command("effect give @s minecraft:fire_resistance 30 0 true"), "commands.effect.give.success.single")
					}
					var cell string
					if row.block != "" {
						cell = fmt.Sprintf("%d %d %d", row.blockX, row.blockY, int(z))
						movingBorderReply(t, d.command("setblock "+cell+" minecraft:"+row.block), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell+" minecraft:"+row.block), "commands.execute.conditional.pass")
					}
					if err := client.Move(row.endX, startY, z, 0, 0, false); err != nil {
						t.Fatal(err)
					}
					checkPose(row.endX)
					waitFrames(2)
					fromFrame, fromDistance := sample()
					waitFrames(3)
					toFrame, toDistance := sample()
					if toFrame <= fromFrame {
						t.Fatalf("player clock did not advance: %d to %d", fromFrame, toFrame)
					}
					if row.overlap {
						fraction, _ := math.Frexp(banked / fromDistance)
						want := math.Ldexp(fromDistance, int(fromFrame-toFrame))
						if fromDistance <= 0 || fromDistance >= banked || fraction != 0.5 || toDistance != want {
							t.Fatalf("frames %d to %d: distance %g to %g, want positive halving from 4.25 and %g at the final frame",
								fromFrame, toFrame, fromDistance, toDistance, want)
						}
					} else if fromDistance != banked || toDistance != banked {
						t.Fatalf("frames %d to %d: distance %g to %g, want %g throughout", fromFrame, toFrame, fromDistance, toDistance, banked)
					}
					t.Logf("frames %d to %d: fall distance %g to %g", fromFrame, toFrame, fromDistance, toDistance)
					if got := health(); (got < 20) != row.hurt || got <= 0 {
						t.Fatalf("health after contact = %g, want hurt=%t with a living player", got, row.hurt)
					}
					if cell != "" {
						movingBorderReply(t, d.command("setblock "+cell+" minecraft:air"), "commands.setblock.success")
					}
					waitFrames(2)
					_, savedDistance := sample()
					waitFrames(2)
					checkLiveFallDistance(t, d, "outside lava", savedDistance)
					if row.resist {
						d.command("damage @s 4 minecraft:lava")
						if got := health(); got != 20 {
							t.Fatalf("Fire Resistance let lava damage change health to %g", got)
						}
						d.command("damage @s 2 minecraft:generic")
						if got := health(); got != 18 {
							t.Fatalf("generic damage with Fire Resistance left health %g, want 18", got)
						}
					}
					d.expectAge(age)
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					saved := readPlayerSaveNBT(t, worldDir, row.name)
					if got := saved["fall_distance"]; got != savedDistance {
						t.Fatalf("saved fall distance = %T(%v), want double %g", got, got, savedDistance)
					}
				})
			}
		})
	}
}
