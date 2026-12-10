//go:build blackbox

package blackbox

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestPlayerAirDragModifierParity compares ordinary travel on cold admission
// and after a glide supplies momentum without an actor movement packet.
func TestPlayerAirDragModifierParity(t *testing.T) {
	const observer = "AirDragWatch"
	jar := blackboxJar(t)
	cases := []struct {
		name                    string
		modifier, dragY, dragXZ float64
		gliding                 bool
	}{
		{"AirDragDefault", 1, 0.98000001907348633, 0.91000002622604370, false},
		{"AirDragTenth", 0.1, 0.99800002574920654, 0, false},
		{"AirDragDouble", 2, 0.96000003814697266, 0, false},
		{"AirDragSaturated", 64, 0, 0, false},
		{"GlideDragDefault", 1, 0.98000001907348633, 0.91000002622604370, true},
		{"GlideDragZero", 0, 1, 1, true},
		{"GlideDragHalf", 0.5, 0.99000000953674316, 0.95500004291534424, true},
	}
	seedDir := filepath.Join(t.TempDir(), "world")
	names := []string{observer}
	for index, row := range cases {
		names = append(names, row.name)
		x := 2.5 + 3*float64(index)
		tag := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{x, float64(162), 2.5}},
			"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{float32(0), float32(0)}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"attributes": nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"id": "minecraft:air_drag_modifier", "base": row.modifier},
			}},
		}
		if row.gliding {
			tag["FallFlying"] = int8(1)
			tag["Rotation"] = nbt.List{Elem: nbt.TagFloat, Items: []any{float32(-45), float32(0)}}
			tag["equipment"] = map[string]any{"chest": map[string]any{"id": "minecraft:elytra", "count": int32(1)}}
		}
		writeColdNativePlayer(t, seedDir, row.name, tag)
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
			cpWorld(t, seedDir, worldDir)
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
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			}
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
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

			for index, row := range cases {
				t.Run(row.name, func(t *testing.T) {
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, packet := range actor.InitialPackets() {
						clock.score(t, packet)
					}
					pos := [3]float64{2.5 + 3*float64(index), 162, 2.5}
					var yaw float32
					if row.gliding {
						yaw = -45
					}
					var tx int32
					read := func() (int32, [3]float64, bool) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						gliding := tag["FallFlying"] == int8(1)
						checkPlayerGlideNBT(t, tag, pos, gliding, yaw, 0)
						if tag["Health"] != float32(20) || tag["fall_distance"] != float64(0) {
							t.Fatalf("frame %d Health=%v fall_distance=%v", frame, tag["Health"], tag["fall_distance"])
						}
						return frame, playerJumpNBTMotion(t, tag), gliding
					}
					waitColdMotionFrame(t, ctx, actor, &clock, max(2, clock.frame+1))
					frame, motion, gliding := read()
					if gliding != row.gliding {
						t.Fatalf("frame %d initial FallFlying=%t, want %t", frame, gliding, row.gliding)
					}
					if row.gliding {
						for frame < 8 {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, motion, gliding = read()
						}
						if !gliding || motion[0] < .01 || motion[2] < .01 {
							t.Fatalf("frame %d glide did not supply horizontal momentum: %.17g", frame, motion)
						}
						var action protocol.Buffer
						action.VarInt(actor.EntityID)
						action.VarInt(6)
						action.VarInt(0)
						if err := actor.SendPacket(server.IDPlayPlayerCommandSB, action.Bytes()); err != nil {
							t.Fatal(err)
						}
						for end := frame + 8; gliding && frame < end; {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, motion, gliding = read()
						}
						if gliding || motion[0] < .004 || motion[2] < .004 {
							t.Fatalf("frame %d expected ordinary travel with momentum: glide=%t Motion=%.17g", frame, gliding, motion)
						}
					} else {
						var wantY float64
						for step := int32(0); step < frame; step++ {
							wantY = (wantY - 0.08) * row.dragY
						}
						if motion != [3]float64{0, wantY, 0} {
							t.Fatalf("frame %d Motion=%.17g, want zero horizontal velocity and MotionY=%.17g", frame, motion, wantY)
						}
					}
					for end := frame + 5; frame < end; {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						observed, got, gliding := read()
						for step := frame; step < observed; step++ {
							if motion[0]*motion[0]+motion[2]*motion[2] < 9e-6 {
								motion[0], motion[2] = 0, 0
							}
							motion[0] *= row.dragXZ
							motion[1] = (motion[1] - 0.08) * row.dragY
							motion[2] *= row.dragXZ
						}
						if gliding || got != motion {
							t.Fatalf("frame %d ordinary Motion=%.17g, want %.17g", observed, got, motion)
						}
						frame = observed
					}
				})
			}
			if target.frozen {
				d.expectAge(age)
			}
		})
	}
}
