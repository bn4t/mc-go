//go:build blackbox

package blackbox

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestPlayerLiveAirDragParity(t *testing.T) {
	const observer, player = "AirDragWatch", "IdleGroundDrag"
	const attribute = "attribute " + player + " minecraft:air_drag_modifier "
	const setReply = "commands.attribute.base_value.set.success"
	pos := [3]float64{2.5, 162, 2.5}
	changes := []struct {
		command, reply string
		motionY        float64
	}{
		{"base set 0.5", setReply, -0.079200000762939454},
		{"base set 64", setReply, 0},
		{"base set 1", setReply, supportedColdMotionY},
		{"modifier add minecraft:drag_probe -0.5 add_value", "commands.attribute.modifier.add.success", -0.079200000762939454},
		{"modifier remove minecraft:drag_probe", "commands.attribute.modifier.remove.success", supportedColdMotionY},
	}

	jar := blackboxJar(t)
	seedDir := filepath.Join(t.TempDir(), "world")
	seed := supportedColdSeed{name: player, pos: pos, ground: 1}
	seed.write(t, seedDir)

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
				}, map[string]string{"ops.json": opsJSONFor(observer, player)}, filepath.Dir(worldDir))
				defer stop()
				addr = address
			} else {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				defer stop()
				s.SetOpLevel(observer, 4)
				s.SetOpLevel(player, 4)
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
			movingBorderReply(t, d.command("setblock 2 161 2 minecraft:stone"), "commands.setblock.success")
			actor := compactSaveOpen(t, ctx, addr, 776, player)
			defer actor.Close()
			clock := coldMotionClock{holder: player}
			for _, packet := range actor.InitialPackets() {
				clock.score(t, packet)
			}
			var tx int32
			read := func() (int32, float64) {
				t.Helper()
				tx++
				frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
				checkJumpProbePose(t, "live drag", tag, pos)
				// The accepted pose and all state besides the downward
				// component stay fixed throughout the operator commands.
				motion := playerJumpNBTMotion(t, tag)
				if motion[0] != 0 || motion[2] != 0 || tag["OnGround"] != int8(1) ||
					tag["FallFlying"] != int8(0) || tag["Health"] != float32(20) || tag["fall_distance"] != float64(0) {
					t.Fatalf("frame %d Motion=%.17g OnGround=%v Health=%v fall_distance=%v", frame, motion, tag["OnGround"], tag["Health"], tag["fall_distance"])
				}
				return frame, motion[1]
			}
			waitColdMotionFrame(t, ctx, actor, &clock, max(2, clock.frame+1))
			if frame, vy := read(); vy != supportedColdMotionY {
				t.Fatalf("frame %d initial MotionY=%.17g, want %.17g", frame, vy, supportedColdMotionY)
			}
			for _, change := range changes {
				movingBorderReply(t, d.command(attribute+change.command), change.reply)
				frame, _ := read()
				waitColdMotionFrame(t, ctx, actor, &clock, frame+3)
				if frame, vy := read(); vy != change.motionY {
					t.Errorf("frame %d after %s: MotionY=%.17g, want %.17g", frame, change.command, vy, change.motionY)
				}
			}
			if target.frozen {
				d.expectAge(age)
			}
		})
	}
}
