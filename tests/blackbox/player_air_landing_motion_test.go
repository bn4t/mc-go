//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerAirLandingMotionParity(t *testing.T) {
	const observer = "AirLandingWatch"
	jar := blackboxJar(t)
	const yaw = float32(-45)
	const floorY = 169
	cases := []struct {
		name, block                                 string
		z, feetY, modifier, airModifier, groundDrag float64
		placeFloorAfterGlide                        bool
	}{
		{"AirLandingStone", "minecraft:stone", 8.5, 170.5, 1, 1, 0.54600006341934204, false},
		{"AirLandingIce", "minecraft:packed_ice", 12.5, 170.5, 1, 1, 0.89180004596710205, false},
		{"FrictionHalf", "minecraft:stone", 16.5, 170.5, 0.5, 1, 0.72800004482269287, false},
		{"FrictionIceTwo", "minecraft:packed_ice", -8.5, 170.5, 2, 1, 0.8736000657081604, false},
		{"FrictionClamp", "minecraft:stone", -12.5, 170.5, 4, 1, 0, false},
		{"AirLandingOpen", "minecraft:air", -16.5, 170.5, 1, 1, 0, false},
		{"ShallowStone", "minecraft:stone", 20.5, 170.025, 1, 1, 0.54600006341934204, true},
		{"ShallowIce", "minecraft:packed_ice", -20.5, 170.025, 1, 1, 0.89180004596710205, true},
		{"FaceStone", "minecraft:stone", 24.5, 170.0, 1, 1, 0.54600006341934204, true},
		{"FaceIce", "minecraft:packed_ice", -24.5, 170.0, 1, 1, 0.89180004596710205, true},
		{"StoneDragZero", "minecraft:stone", 28.5, 170, 1, 0, 0.60000002384185791, true},
		{"IceDragDouble", "minecraft:packed_ice", -28.5, 170, 0.5, 2, 0.81180006265640259, true},
	}
	seed := filepath.Join(t.TempDir(), "world")
	names := []string{observer}
	for _, row := range cases {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{10.5, row.feetY, row.z}},
			"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{yaw, float32(0)}},
			"FallFlying":     int8(1),
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"equipment":      map[string]any{"chest": map[string]any{"id": "minecraft:elytra", "count": int32(1)}},
			"attributes": nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"id": "minecraft:friction_modifier", "base": row.modifier},
				map[string]any{"id": "minecraft:air_drag_modifier", "base": row.airModifier},
			}},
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

			var groundWitnessed bool
			for _, row := range cases {
				t.Run(row.name, func(t *testing.T) {
					wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{10.5, row.feetY, row.z}}
					wantRotation := nbt.List{Elem: nbt.TagFloat, Items: []any{yaw, float32(0)}}
					floor := row.block != "minecraft:air"
					floorGap := row.feetY - (floorY + 1)
					cell := fmt.Sprintf("10 %d %d ", floorY, int(row.z-0.5))
					if row.placeFloorAfterGlide {
						movingBorderReply(t, d.command("execute if block "+cell+"minecraft:air"), "commands.execute.conditional.pass")
					} else {
						if floor {
							movingBorderReply(t, d.command("setblock "+cell+row.block), "commands.setblock.success")
						}
						movingBorderReply(t, d.command("execute if block "+cell+row.block), "commands.execute.conditional.pass")
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, packet := range actor.InitialPackets() {
						clock.score(t, packet)
					}
					var tx int32
					read := func() (int32, [3]float64, bool, bool) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						if !reflect.DeepEqual(tag["Pos"], wantPos) || !reflect.DeepEqual(tag["Rotation"], wantRotation) {
							t.Fatalf("frame %d Pos=%v Rotation=%v, want %v and %v", frame, tag["Pos"], tag["Rotation"], wantPos, wantRotation)
						}
						ground, ok := tag["OnGround"].(int8)
						flag, hasGlide := tag["FallFlying"].(int8)
						if !ok || (ground != 0 && ground != 1) || !hasGlide || (flag != 0 && flag != 1) ||
							tag["Health"] != float32(20) || tag["fall_distance"] != float64(0) {
							t.Fatalf("frame %d OnGround=%v FallFlying=%v Health=%v fall distance=%v", frame, tag["OnGround"], tag["FallFlying"], tag["Health"], tag["fall_distance"])
						}
						return frame, playerJumpNBTMotion(t, tag), flag == 1, ground == 1
					}
					frame, motion, gliding, grounded := read()
					for frame < 8 {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						frame, motion, gliding, grounded = read()
					}
					if !gliding || grounded {
						t.Fatalf("frame %d missed airborne glide: glide=%t ground=%t", frame, gliding, grounded)
					}
					var action protocol.Buffer
					action.VarInt(actor.EntityID)
					action.VarInt(6)
					action.VarInt(0)
					if err := actor.SendPacket(server.IDPlayPlayerCommandSB, action.Bytes()); err != nil {
						t.Fatal(err)
					}
					for gliding {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						frame, motion, gliding, grounded = read()
					}
					// Cancellation can be acknowledged before the first ordinary travel frame.
					if grounded || (!row.placeFloorAfterGlide && motion[1] <= -floorGap) || motion[0] < 0.01 || motion[2] < 0.01 {
						t.Fatalf("frame %d needs airborne momentum before reaching the floor: ground=%t Motion=%.17g", frame, grounded, motion)
					}
					airDrag := float64(float32(0.91))
					verticalDrag := float64(float32(0.98))
					switch row.airModifier {
					case 0:
						airDrag, verticalDrag = 1, 1
					case 2:
						airDrag, verticalDrag = 0.82000005245208740, 0.96000003814697266
					}
					start := frame
					var landingFrame int32
					if row.placeFloorAfterGlide {
						movingBorderReply(t, d.command("setblock "+cell+row.block), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell+row.block), "commands.execute.conditional.pass")
						for !grounded && frame < start+8 {
							frame, motion, gliding, grounded = read()
							if !grounded {
								time.Sleep(2 * time.Millisecond)
							}
						}
						if gliding || !grounded || motion[1] != -0.08*verticalDrag || motion[0]*motion[0]+motion[2]*motion[2] < 9e-6 {
							t.Fatalf("frame %d needs grounded residual motion after floor placement: glide=%t ground=%t Motion=%.17g", frame, gliding, grounded, motion)
						}
						groundWitnessed = true
						landingFrame, start = frame, frame
					}
					for frame < start+12 {
						// Poll as the floor enters reach. Waiting
						// for a score before asking can miss the transient ground bit.
						if !floor || (landingFrame == 0 && motion[1] > -floorGap/2) {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						}
						observed, got, gliding, onGround := read()
						if observed == frame {
							time.Sleep(2 * time.Millisecond)
							continue
						}
						land := grounded
						for f := frame + 1; f <= observed; f++ {
							if motion[0]*motion[0]+motion[2]*motion[2] < 9e-6 {
								motion[0], motion[2] = 0, 0
							}
							horizontalDrag := airDrag
							if land {
								horizontalDrag = row.groundDrag
							}
							land = floor && motion[1] < -floorGap
							if land {
								if landingFrame == 0 {
									landingFrame = f
								}
								motion[1] = 0
							}
							motion[0] *= horizontalDrag
							motion[1] = (motion[1] - 0.08) * verticalDrag
							motion[2] *= horizontalDrag
						}
						if gliding || onGround != land || !glideMotionNear(got, motion) {
							t.Fatalf("frame %d glide=%t ground=%t Motion=%.17g, want ground=%t Motion=%.17g", observed, gliding, onGround, got, land, motion)
						}
						if onGround {
							groundWitnessed = true
							t.Logf("ordinary landing at frame %d Motion=%.17g", observed, got)
						}
						if landingFrame != 0 && observed >= landingFrame+2 {
							t.Logf("after %s contact at frame %d, frame %d Motion=%.17g", row.block, landingFrame, observed, got)
							return
						}
						frame, grounded = observed, onGround
					}
					if floor || motion[1] > -floorGap {
						t.Fatalf("floor=%t landing window unfinished by frame %d Motion=%.17g", floor, frame, motion)
					}
				})
			}
			if !groundWitnessed {
				t.Fatal("no observed grounded frame in the floor cases")
			}

			if target.frozen {
				d.expectAge(age)
			}
		})
	}
}
