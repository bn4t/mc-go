//go:build blackbox

package blackbox

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerGlideBoostMotionParity(t *testing.T) {
	const owner, observer = "BoostGlider", "BoostWatch"
	jar := blackboxJar(t)
	look := []struct {
		name       string
		yaw, pitch float32
		x, y, z    float64
		cosSquared float64
		frozen     bool
	}{
		{name: "level", z: 1, cosSquared: 1},
		{name: "angled", yaw: -67, pitch: 31, x: 0.7890124320983887, y: -0.5150070190429688,
			z: 0.33500319719314575, cosSquared: 0.734735803184343},
		{name: "frozen-step", z: 1, cosSquared: 1, frozen: true},
	}
	for _, row := range look {
		t.Run(row.name, func(t *testing.T) {
			seed := filepath.Join(t.TempDir(), "world")
			pos := [3]float64{10.5, 170.5, 8.5}
			writeColdNativePlayer(t, seed, owner, map[string]any{
				"DataVersion":    int32(world.DataVersion26_2),
				"Dimension":      "minecraft:overworld",
				"UUID":           coldMotionUUIDNBT(server.OfflineUUID(owner)),
				"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{pos[0], pos[1], pos[2]}},
				"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{row.yaw, row.pitch}},
				"Health":         float32(20),
				"playerGameType": int32(server.GameModeSurvival),
				"FallFlying":     int8(1),
				"equipment":      map[string]any{"chest": map[string]any{"id": "minecraft:elytra", "count": int32(1)}},
				"Inventory": nbt.List{Elem: nbt.TagCompound, Items: []any{
					map[string]any{"Slot": int8(0), "id": "minecraft:firework_rocket", "count": int32(1), "components": map[string]any{
						"minecraft:fireworks": map[string]any{"flight_duration": int8(3)},
					}},
				}},
			})
			for _, endpoint := range []string{"vanilla", "mc-go"} {
				t.Run(endpoint, func(t *testing.T) {
					worldDir := filepath.Join(t.TempDir(), "world")
					cpWorld(t, seed, worldDir)
					var addr string
					if endpoint == "vanilla" {
						address, stop := startVanillaInDir(t, jar, expiryPort(t), map[string]string{
							"view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
						}, map[string]string{"ops.json": opsJSONFor(owner, observer)}, filepath.Dir(worldDir))
						defer stop()
						addr = address
					} else {
						s, address, stop := nativeSavePublicServer(t, worldDir)
						defer stop()
						s.SetOpLevel(owner, 4)
						s.SetOpLevel(observer, 4)
						addr = address
					}
					ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
					defer cancel()
					watch := compactSaveOpen(t, ctx, addr, 776, observer)
					defer watch.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: watch}
					var frozenAge int64
					if row.frozen {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						frozenAge = d.age()
					}
					movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
					movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")

					actor := compactSaveOpen(t, ctx, addr, 776, owner)
					defer actor.Close()
					clock := coldMotionClock{holder: owner}
					for _, packet := range actor.InitialPackets() {
						clock.score(t, packet)
					}
					var tx int32
					sample := func() (int32, [3]float64) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						checkPlayerGlideNBT(t, tag, pos, true, row.yaw, row.pitch)
						if tag["Health"] != float32(20) {
							t.Fatalf("frame %d health=%v, want 20", frame, tag["Health"])
						}
						return frame, playerJumpNBTMotion(t, tag)
					}
					// A fixed look keeps horizontal motion in a single
					// direction. Use the recorded look vector to model
					// motion in that plane, including the rocket's thrust.
					lookH := math.Sqrt(row.x*row.x + row.z*row.z)
					dirX, dirZ := row.x/lookH, row.z/lookH
					next := func(m [3]float64, boost bool) [3]float64 {
						h, y := dirX*m[0]+dirZ*m[2], m[1]
						if boost {
							h = 0.5*h + 0.85*lookH
							y = 0.5*y + 0.85*row.y
						}
						if h < 0.003 {
							h = 0
						}
						if math.Abs(y) < 0.003 {
							y = 0
						}
						y -= 0.08 * (1 - 0.75*row.cosSquared)
						dive := max(0, -y) * 0.1 * row.cosSquared
						h = (h + 0.9*dive) * float64(float32(0.99))
						y = (y + dive) * float64(float32(0.98))
						return [3]float64{h * dirX, y, h * dirZ}
					}
					var evaluated int32
					var before [3]float64
					checkUnboosted := func(until int32) int32 {
						t.Helper()
						for {
							frame, got := sample()
							for ; evaluated < frame; evaluated++ {
								before = next(before, false)
							}
							if !glideMotionNear(got, before) {
								t.Fatalf("unboosted frame %d Motion=%.17g, want %.17g", frame, got, before)
							}
							if frame >= until {
								return frame
							}
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						}
					}
					first := checkUnboosted(8)
					var use protocol.Buffer
					use.VarInt(0)
					use.VarInt(1)
					use.Float(row.yaw)
					use.Float(row.pitch)
					if err := actor.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
						t.Fatal(err)
					}
					const finishAfter = 13
					// A flight-duration-three rocket is still burning
					// throughout this short running-world sample.
					boostFrames := int32(40)
					if row.frozen {
						first = checkUnboosted(first + 4)
						d.expectAge(frozenAge)
						movingBorderReply(t, d.command("execute if entity @e[type=minecraft:firework_rocket]"), "commands.execute.conditional.pass_count")
						d.step(frozenAge, 3)
						boostFrames = 3
					}

					// A use or step request can arrive between player
					// frames. Keep only launch frames that explain every
					// sampled velocity before, during, and after thrust.
					starts := make([]int32, 0, 9)
					for f := first + 1; f <= first+9; f++ {
						starts = append(starts, f)
					}
					var final [3]float64
					for frame := first; frame < first+finishAfter; {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						frame, final = sample()
						valid := starts[:0]
						for _, start := range starts {
							want := before
							for f := first + 1; f <= frame; f++ {
								want = next(want, f >= start && f < start+boostFrames)
							}
							if glideMotionNear(final, want) {
								valid = append(valid, start)
							}
						}
						starts = valid
						if len(starts) == 0 {
							t.Fatalf("frame %d Motion=%.17g, no boost-before-travel trajectory from frame %d Motion=%.17g",
								frame, final, first, before)
						}
					}
					if len(starts) != 1 || final[0]*final[0]+final[2]*final[2] < 0.5 {
						t.Fatalf("boost was not established, launch frames=%v final Motion=%.17g", starts, final)
					}
					if row.frozen {
						d.expectAge(frozenAge + int64(boostFrames))
					}
					t.Logf("first boost on player frame %d, final Motion=%.17g", starts[0], final)
				})
			}
		})
	}
}
