//go:build blackbox

package blackbox

import (
	"context"
	"encoding/json"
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

func TestPlayerFallAdvancementResetParity(t *testing.T) {
	jar := blackboxJar(t)
	const advancement = "minecraft:adventure/fall_from_world_height"
	const criterion = "fall_from_world_height"
	const startX, approachY, contactY, floorY = 10.5, -56.5, -59.25, -60.0
	const score = "FallFrames"
	cases := []struct {
		name                  string
		startY, endX          float64
		webX, webY            int
		mode                  int32
		contactOwns, landOwns bool
	}{
		{"FallClear", 400, startX, 0, 0, server.GameModeCreative, false, true},
		{"FallFeetRay", 400, startX, 10, -60, server.GameModeCreative, false, false},
		{"FallUpperBody", 400, 13.5, 13, -58, server.GameModeCreative, true, true},
		{"FallOriginLow", 320.75, startX, 0, 0, server.GameModeCreative, false, false},
		{"FallOriginHigh", 321.25, startX, 0, 0, server.GameModeCreative, false, true},
		{"FallLethal", 400, startX, 0, 0, server.GameModeSurvival, false, false},
	}
	seed := filepath.Join(t.TempDir(), "world")
	var names []string
	for i, row := range cases {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{startX, row.startY, 8.5 + float64(i)*3}},
			"Health":         float32(20),
			"NoGravity":      int8(1),
			"playerGameType": row.mode,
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
					ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer client.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: client}
					z := 8.5 + float64(i)*3
					if i == 0 {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("scoreboard objectives add "+score+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
					}
					waitColdFireFrames(t, d, `execute if score @s `+score+` matches 1.. run tellraw @s "fall-clock-ready"`, "fall-clock-ready")
					age := d.age()
					frame := func() int32 {
						t.Helper()
						return readEndReturnInteger(t, d, "scoreboard players get @s "+score, "commands.scoreboard.players.get.success")
					}
					waitFrames := func() {
						t.Helper()
						until := frame() + 2
						for frame() < until {
							time.Sleep(10 * time.Millisecond)
						}
					}
					checkPose := func(x, y float64, ground int8, health float32) {
						t.Helper()
						cmd := fmt.Sprintf("execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:%db,Health:%gf} run tellraw @s %q",
							x, y, z, ground, health, "fall-reset-pose")
						waitColdFireFrames(t, d, cmd, "fall-reset-pose")
					}
					checkProgress := func(phase string, want bool) {
						t.Helper()
						condition := "unless"
						if want {
							condition = "if"
						}
						const token = "fall-progress-" + criterion
						cmd := fmt.Sprintf("execute %s entity @s[advancements={%s=true}] run tellraw @s %q", condition, advancement, token)
						if !slices.ContainsFunc(d.command(cmd), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
							t.Errorf("%s: want advancement completed=%t", phase, want)
						}
					}
					move := func(x, y float64, ground bool) {
						t.Helper()
						if err := client.Move(x, y, z, 0, 0, ground); err != nil {
							t.Fatal(err)
						}
					}
					var web string
					if row.webX != 0 {
						web = fmt.Sprintf("%d %d %d", row.webX, row.webY, int(z))
						movingBorderReply(t, d.command("setblock "+web+" minecraft:cobweb"), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+web+" minecraft:cobweb"), "commands.execute.conditional.pass")
					}
					checkPose(startX, row.startY, 0, 20)
					checkProgress("at admission", false)
					firstY := row.startY - 2
					move(startX, firstY, false)
					checkPose(startX, firstY, 0, 20)
					checkLiveFallDistance(t, d, "first descent", 2)
					waitFrames()
					// Pace the long descent inside the vanilla movement limit.
					for y := firstY - 6; y > approachY; y -= 6 {
						move(startX, y, false)
						time.Sleep(55 * time.Millisecond)
					}
					move(startX, approachY, false)
					checkPose(startX, approachY, 0, 20)
					checkLiveFallDistance(t, d, "before contact", row.startY-approachY)
					checkProgress("before contact", false)

					move(row.endX, contactY, false)
					checkPose(row.endX, contactY, 0, 20)
					waitFrames()
					distance := row.startY - contactY
					if web != "" {
						distance = 0
					}
					checkLiveFallDistance(t, d, "after airborne move", distance)
					checkProgress("after airborne move", row.contactOwns)
					if web != "" {
						movingBorderReply(t, d.command("setblock "+web+" minecraft:air"), "commands.setblock.success")
					}
					move(row.endX, floorY, true)
					wantHealth := float32(20)
					if row.mode == server.GameModeSurvival {
						wantHealth = 0
					}
					checkPose(row.endX, floorY, 1, wantHealth)
					checkProgress("after landing", row.landOwns)
					d.expectAge(age)

					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					id := server.DashUUID(server.OfflineUUID(row.name))
					raw, err := os.ReadFile(filepath.Join(worldDir, "players", "advancements", id+".json"))
					if err != nil {
						t.Fatal(err)
					}
					var saved map[string]json.RawMessage
					if err := json.Unmarshal(raw, &saved); err != nil {
						t.Fatal(err)
					}
					var progress struct {
						Criteria map[string]string
						Done     bool
					}
					if body := saved[advancement]; body != nil {
						if err := json.Unmarshal(body, &progress); err != nil {
							t.Fatal(err)
						}
					}
					if progress.Done != row.landOwns || (progress.Criteria[criterion] != "") != row.landOwns {
						t.Errorf("saved advancement = %+v, want completed=%t", progress, row.landOwns)
					}
				})
			}
		})
	}
}
