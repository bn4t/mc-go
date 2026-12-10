//go:build blackbox

package blackbox

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPlayerGlideMotionParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader = "GlideWatch"
	type glideCase struct {
		name            string
		yaw, pitch      float32
		direction       [2]float64
		cosSquared      float64
		pullUp          float64
		gravity         float64
		slowTicks       int32
		gliding, seeded bool
		handoff         string
	}
	forward := [2]float64{0, 1}
	rows := []glideCase{
		{name: "GlideDry", gravity: 0.08},
		{name: "GlideDefault", direction: forward, cosSquared: 1, gravity: 0.08, gliding: true},
		{name: "GlideNoGravity", direction: forward, cosSquared: 1, gliding: true},
		{name: "GlideLowGravity", direction: forward, cosSquared: 1, gravity: 0.02, gliding: true},
		{name: "GlideSlow", direction: forward, cosSquared: 1, gravity: 0.08, slowTicks: -1, gliding: true},
		{name: "GlideExpiry", direction: forward, cosSquared: 1, gravity: 0.08, slowTicks: 5, gliding: true},
		{name: "GlideSaved", direction: forward, cosSquared: 1, gravity: 0.08, gliding: true, seeded: true},
		{name: "GlideLookUp", yaw: 23, pitch: -13, direction: [2]float64{-0.39074263028221096, 0.9204999711461915},
			cosSquared: 0.9493970247365923, pullUp: 0.008995883464813233, gravity: 0.08, gliding: true},
		{name: "GlideLookDown", yaw: -67, pitch: 31, direction: [2]float64{0.9204682230284493, 0.3908174131162132},
			cosSquared: 0.734735803184343, gravity: 0.08, gliding: true},
		{name: "GlideVertical", yaw: 90, pitch: 90, direction: [2]float64{-1, 0},
			cosSquared: 1.9106856158949172e-15, gravity: 0.08, gliding: true},
		{name: "GlideStart", gravity: 0.08, handoff: "toggle"},
		{name: "GlideCancel", direction: forward, cosSquared: 1, gravity: 0.08, gliding: true, handoff: "toggle"},
		{name: "GlideGearLoss", direction: forward, cosSquared: 1, gravity: 0.08, gliding: true, handoff: "gear"},
		{name: "GlideLevitate", direction: forward, cosSquared: 1, gravity: 0.08, gliding: true, handoff: "levitation"},
	}
	position := func(i int) [3]float64 { return [3]float64{10.5, 170.5, 8.5 + float64(i)*3} }
	seed := filepath.Join(t.TempDir(), "world")
	names := []string{loader}
	for i, row := range rows {
		names = append(names, row.name)
		pos := position(i)
		saved := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{pos[0], pos[1], pos[2]}},
			"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{row.yaw, row.pitch}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
		}
		if row.gliding {
			saved["FallFlying"] = int8(1)
		}
		if row.gliding || row.handoff == "toggle" {
			saved["equipment"] = map[string]any{"chest": map[string]any{"id": "minecraft:elytra", "count": int32(1)}}
		}
		if row.seeded {
			saved["Motion"] = nbt.List{Elem: nbt.TagDouble, Items: []any{0.25, 0.35, -0.5}}
		}
		if row.gravity == 0 {
			saved["NoGravity"] = int8(1)
		} else if row.gravity != 0.08 {
			saved["attributes"] = nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"id": "minecraft:gravity", "base": row.gravity},
			}}
		}
		if row.slowTicks != 0 {
			saved["active_effects"] = nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"id": "minecraft:slow_falling", "duration": row.slowTicks},
			}}
		}
		writeColdNativePlayer(t, seed, row.name, saved)
	}
	for _, target := range []struct {
		name            string
		vanilla, frozen bool
	}{
		{"vanilla", true, true},
		{"mc-go", false, true},
		{"vanilla-running", true, false},
		{"mc-go-running", false, false},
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
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			}
			ctx, cancel := context.WithTimeout(t.Context(), 85*time.Second)
			defer cancel()
			watch := compactSaveOpen(t, ctx, addr, 776, loader)
			defer watch.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: watch}
			var age int64
			if target.frozen {
				movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
				age = d.age()
			}
			movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")
			for i, row := range rows {
				if !target.frozen && row.slowTicks <= 0 && row.handoff == "" {
					continue
				}
				t.Run(row.name, func(t *testing.T) {
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, packet := range actor.InitialPackets() {
						clock.score(t, packet)
					}
					var tx, evaluated int32
					var speed, vy float64
					// A fixed look puts all horizontal travel along a single
					// direction. Compute the expected trajectory in that plane.
					next := func(frame int32) [3]float64 {
						const dragY, dragH = float64(float32(0.98)), float64(float32(0.99))
						if !row.gliding {
							vy = (vy - row.gravity) * dragY
							return [3]float64{0, vy, 0}
						}
						if speed < 0.003 {
							speed = 0
						}
						if math.Abs(vy) < 0.003 {
							vy = 0
						}
						gravity := row.gravity
						if vy <= 0 && (row.slowTicks < 0 || row.slowTicks > frame) {
							gravity = min(gravity, 0.01)
						}
						vy -= gravity * (1 - 0.75*row.cosSquared)
						dive := max(0, -vy) * 0.1 * row.cosSquared
						lift := speed * row.pullUp
						speed = (speed + 0.9*(dive-lift)) * dragH
						vy = (vy + dive + 3.2*lift) * dragY
						return [3]float64{speed * row.direction[0], vy, speed * row.direction[1]}
					}
					var want [3]float64
					read := func() (int32, map[string]any) {
						t.Helper()
						tx++
						return queryPlayerMotionTag(t, ctx, actor, &clock, tx)
					}
					sample := func() int32 {
						t.Helper()
						frame, tag := read()
						checkPlayerGlideNBT(t, tag, position(i), row.gliding, row.yaw, row.pitch)
						if tag["Health"] != float32(20) || (tag["NoGravity"] == int8(1)) != (row.gravity == 0) {
							t.Fatalf("frame %d health=%v NoGravity=%v", frame, tag["Health"], tag["NoGravity"])
						}
						checkGlideSlowFalling(t, tag, row.slowTicks, frame)
						for evaluated < frame {
							evaluated++
							want = next(evaluated)
						}
						if got := playerJumpNBTMotion(t, tag); !glideMotionNear(got, want) {
							t.Fatalf("frame %d Motion = %.17g, want %.17g", frame, got, want)
						}
						return frame
					}
					var frame int32
					for frame = sample(); frame < 8; frame = sample() {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
					}
					t.Logf("checked through player frame %d, Motion=%.17g", frame, want)
					if row.name == "GlideDefault" || row.name == "GlideSlow" {
						movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
						saved := readPlayerSaveNBT(t, worldDir, row.name)
						checkPlayerGlideNBT(t, saved, position(i), true, row.yaw, row.pitch)
						got := playerJumpNBTMotion(t, saved)
						afterSave, _ := read()
						for ; !glideMotionNear(got, want); want = next(frame) {
							if frame >= afterSave {
								t.Fatalf("saved Motion %.17g is outside the live glide trajectory", got)
							}
							frame++
						}
						t.Logf("flushed native Motion=%.17g at player frame %d", got, frame)
					}
					switch row.handoff {
					case "toggle":
						var action protocol.Buffer
						action.VarInt(actor.EntityID)
						action.VarInt(6)
						action.VarInt(0)
						if err := actor.SendPacket(server.IDPlayPlayerCommandSB, action.Bytes()); err != nil {
							t.Fatal(err)
						}
					case "gear":
						movingBorderReply(t, d.command("item replace entity "+row.name+" armor.chest with minecraft:air"),
							"commands.item.entity.set.success.single")
					case "levitation":
						movingBorderReply(t, d.command("effect give "+row.name+" minecraft:levitation 2 0"),
							"commands.effect.give.success.single")
					}
					if row.handoff != "" {
						checkGlideVelocityHandoff(t, ctx, actor, &clock, read, position(i), frame, want, row.gliding, row.handoff == "levitation")
					}
				})
			}
			if target.frozen {
				d.expectAge(age)
			}
		})
	}
}

func checkGlideVelocityHandoff(t *testing.T, ctx context.Context, actor *conformance.PlayClient, clock *coldMotionClock,
	read func() (int32, map[string]any), position [3]float64, frame int32, motion [3]float64, gliding, levitating bool,
) {
	t.Helper()
	first := frame
	var switchFrame int32
	for frame < first+8 {
		observed, tag := read()
		flag := tag["FallFlying"] == int8(1)
		checkPlayerGlideNBT(t, tag, position, flag, 0, 0)
		got := playerJumpNBTMotion(t, tag)
		if switchFrame == 0 && flag != gliding {
			// The flag can change between two player frames. The first
			// query showing it may still hold the final pre-transition step.
			for candidate := frame + 1; candidate <= observed+1; candidate++ {
				want := motion
				for at := frame + 1; at <= observed; at++ {
					want = neutralGlideHandoffStep(want, (at < candidate) == gliding, levitating)
				}
				if glideMotionNear(got, want) {
					switchFrame = candidate
					break
				}
			}
			if switchFrame == 0 {
				t.Fatalf("frame %d changed glide state but lost the travel trajectory: Motion=%.17g after frame %d Motion=%.17g",
					observed, got, frame, motion)
			}
		}
		if switchFrame != 0 && flag == gliding {
			t.Fatalf("frame %d glide flag reverted after the transition", observed)
		}
		for at := frame + 1; at <= observed; at++ {
			beforeSwitch := switchFrame == 0 || at < switchFrame
			motion = neutralGlideHandoffStep(motion, beforeSwitch == gliding, levitating)
		}
		if !glideMotionNear(got, motion) {
			t.Fatalf("frame %d glide=%t Motion=%.17g, want %.17g", observed, flag, got, motion)
		}
		frame = observed
		if frame < first+8 {
			waitColdMotionFrame(t, ctx, actor, clock, frame+1)
		}
	}
	if switchFrame == 0 || frame-switchFrame < 3 {
		t.Fatalf("only observed through frame %d with first new travel frame %d", frame, switchFrame)
	}
	t.Logf("glide=%t from travel frame %d, with continuous Motion through frame %d", !gliding, switchFrame, frame)
}

func neutralGlideHandoffStep(motion [3]float64, gliding, levitating bool) [3]float64 {
	const dragY = float64(float32(0.98))
	y, z := motion[1], motion[2]
	if math.Abs(y) < 0.003 {
		y = 0
	}
	if math.Abs(z) < 0.003 {
		z = 0
	}
	if !gliding {
		if levitating {
			y += (0.05 - y) * 0.2
		} else {
			y -= 0.08
		}
		return [3]float64{0, y * dragY, z * float64(float32(0.91))}
	}
	y -= 0.02
	dive := max(0, -y) * 0.1
	return [3]float64{0, (y + dive) * dragY, (z + 0.9*dive) * float64(float32(0.99))}
}

func checkPlayerGlideNBT(t *testing.T, tag map[string]any, position [3]float64, gliding bool, yaw, pitch float32) {
	t.Helper()
	pos, ok := tag["Pos"].(nbt.List)
	if !ok || pos.Elem != nbt.TagDouble || len(pos.Items) != 3 ||
		pos.Items[0] != position[0] || pos.Items[1] != position[1] || pos.Items[2] != position[2] {
		t.Fatalf("Pos=%v, want double list %v", tag["Pos"], position)
	}
	var wantFlag int8
	if gliding {
		wantFlag = 1
	}
	if tag["FallFlying"] != wantFlag || tag["OnGround"] != int8(0) {
		t.Fatalf("FallFlying=%v OnGround=%v, want bytes %d and 0", tag["FallFlying"], tag["OnGround"], wantFlag)
	}
	rotation, ok := tag["Rotation"].(nbt.List)
	if !ok || rotation.Elem != nbt.TagFloat || len(rotation.Items) != 2 ||
		rotation.Items[0] != yaw || rotation.Items[1] != pitch {
		t.Fatalf("Rotation=%v, want float list [%v %v]", tag["Rotation"], yaw, pitch)
	}
}

func checkGlideSlowFalling(t *testing.T, tag map[string]any, duration, frame int32) {
	t.Helper()
	if duration > 0 {
		duration = max(0, duration-frame)
	}
	effects, _ := tag["active_effects"].(nbt.List)
	var got any
	for _, item := range effects.Items {
		effect, _ := item.(map[string]any)
		if effect["id"] == "minecraft:slow_falling" {
			got = effect["duration"]
		}
	}
	var want any
	if duration != 0 {
		want = duration
	}
	if got != want {
		t.Fatalf("frame %d Slow Falling duration=%v, want %v", frame, got, want)
	}
}

func glideMotionNear(got, want [3]float64) bool {
	// The one-dimensional reference projects only at the end. Allow
	// rounding from repeated projection in the three-component path.
	for i := range want {
		if !(math.Abs(got[i]-want[i]) <= math.Abs(want[i])*1e-13+1e-30) {
			return false
		}
	}
	return true
}
