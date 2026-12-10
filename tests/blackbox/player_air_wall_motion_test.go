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
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerAirWallMotionParity(t *testing.T) {
	const observer = "AirWallWatch"
	jar := blackboxJar(t)
	cases := []struct {
		name    string
		pos     [3]float64
		yaw     float32
		blocked [3]bool
	}{
		{"AirWallZ", [3]float64{10.5, 170.5, 8.695}, -30, [3]bool{2: true}},
		{"AirWallX", [3]float64{10.695, 170.5, 12.695}, -60, [3]bool{0: true}},
		{"AirWallCorner", [3]float64{10.695, 170.5, 16.695}, -45, [3]bool{0: true, 2: true}},
		{"AirWallOpen", [3]float64{10.695, 170.5, 20.695}, -45, [3]bool{}},
	}
	seed := filepath.Join(t.TempDir(), "world")
	names := []string{observer}
	for _, row := range cases {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{row.pos[0], row.pos[1], row.pos[2]}},
			"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{row.yaw, float32(0)}},
			"FallFlying":     int8(1),
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"equipment":      map[string]any{"chest": map[string]any{"id": "minecraft:elytra", "count": int32(1)}},
		})
	}
	for _, target := range []struct {
		name            string
		vanilla, frozen bool
	}{
		{"vanilla", true, true}, {"mc-go", false, true},
		{"vanilla-running", true, false}, {"mc-go-running", false, false},
	} {
		t.Run(target.name, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			cpWorld(t, seed, worldDir)
			var addr string
			if target.vanilla {
				address, stop := startVanillaInDir(t, jar, expiryPort(t), map[string]string{
					"view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
				}, map[string]string{"ops.json": opsJSONFor(names...)}, filepath.Dir(worldDir))
				defer stop()
				addr = address
			} else {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				defer stop()
				s.SetOpLevel(observer, 4)
				for _, row := range cases {
					s.SetOpLevel(row.name, 4)
				}
				addr = address
			}
			ctx, cancel := context.WithTimeout(t.Context(), 85*time.Second)
			defer cancel()
			watch := compactSaveOpen(t, ctx, addr, 776, observer)
			defer watch.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: watch}
			var age int64
			if target.frozen {
				movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
				age = d.age()
			}
			movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")

			for _, row := range cases {
				t.Run(row.name, func(t *testing.T) {
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, packet := range actor.InitialPackets() {
						clock.score(t, packet)
					}
					var tx int32
					read := func() (int32, [3]float64, bool) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						gliding := tag["FallFlying"] == int8(1)
						checkPlayerGlideNBT(t, tag, row.pos, gliding, row.yaw, 0)
						if tag["Health"] != float32(20) || tag["fall_distance"] != float64(0) {
							t.Fatalf("frame %d Health=%v fall distance=%v", frame, tag["Health"], tag["fall_distance"])
						}
						return frame, playerJumpNBTMotion(t, tag), gliding
					}
					frame, _, gliding := read()
					for frame < 8 {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						frame, _, gliding = read()
					}
					if !gliding {
						t.Fatal("the cold player lost its glide before the wall test")
					}
					var action protocol.Buffer
					action.VarInt(actor.EntityID)
					action.VarInt(6)
					action.VarInt(0)
					if err := actor.SendPacket(server.IDPlayPlayerCommandSB, action.Bytes()); err != nil {
						t.Fatal(err)
					}
					var motion [3]float64
					until := frame + 5
					for frame < until {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						frame, motion, gliding = read()
					}
					if gliding || motion[0] < 0.008 || motion[2] < 0.008 || motion[1] >= 0 {
						t.Fatalf("frame %d needs ordinary descent with momentum on both axes: glide=%t Motion=%.17g", frame, gliding, motion)
					}

					for axis, blocked := range row.blocked {
						if !blocked {
							continue
						}
						block := [3]int{int(row.pos[0]), 170, int(row.pos[2])}
						block[axis]++
						x, z := block[0], block[2]
						movingBorderReply(t, d.command(fmt.Sprintf("fill %d 169 %d %d 172 %d minecraft:stone", x, z, x, z)), "commands.fill.success")
						movingBorderReply(t, d.command(fmt.Sprintf("execute if block %d 170 %d minecraft:stone", x, z)), "commands.execute.conditional.pass")
					}

					// The fill can arrive on either side of a player
					// frame. A blocked component must become exactly
					// zero while gravity and the tangential drag continue.
					var contacts [3]int32
					start := frame
					for frame < start+7 {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						observed, got, gliding := read()
						for f := frame; f < observed; f++ {
							if motion[0]*motion[0]+motion[2]*motion[2] < 9e-6 {
								motion[0], motion[2] = 0, 0
							}
							if math.Abs(motion[1]) < 0.003 {
								motion[1] = 0
							}
							motion[0] *= float64(float32(0.91))
							motion[1] = (motion[1] - 0.08) * float64(float32(0.98))
							motion[2] *= float64(float32(0.91))
						}
						for axis, blocked := range row.blocked {
							if blocked && contacts[axis] == 0 && got[axis] == 0 && motion[axis] != 0 {
								contacts[axis] = observed
								motion[axis] = 0
							}
						}
						if gliding || !glideMotionNear(got, motion) {
							t.Fatalf("frame %d glide=%t Motion=%.17g, want ordinary air Motion=%.17g", observed, gliding, got, motion)
						}
						frame = observed
					}
					for axis, blocked := range row.blocked {
						if blocked && contacts[axis] == 0 {
							t.Fatalf("wall never cleared axis %d through frame %d: Motion=%.17g", axis, frame, motion)
						}
					}
					t.Logf("X/Z contact frames [%d %d], final frame %d Motion=%.17g", contacts[0], contacts[2], frame, motion)
				})
			}
			if target.frozen {
				d.expectAge(age)
			}
		})
	}
}
