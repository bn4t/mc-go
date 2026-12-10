//go:build blackbox

package blackbox

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// TestPlayerSupportRemovalParity checks an idle tracked body across an
// operator block edit without any movement packet from the actor.
func TestPlayerSupportRemovalParity(t *testing.T) {
	const observer = "SupportWatch"
	jar := blackboxJar(t)
	cases := []struct {
		name, removeCell, remainingCell string
		pos                             [3]float64
	}{
		{"SupportRemoved", "2 161 2", "", [3]float64{2.5, 162, 2.5}},
		{"SupportRetained", "4 161 2", "5 161 2", [3]float64{5, 162, 2.5}},
	}
	seedDir := filepath.Join(t.TempDir(), "world")
	names := []string{observer}
	for _, row := range cases {
		names = append(names, row.name)
		seed := supportedColdSeed{name: row.name, pos: row.pos, ground: 1}
		seed.write(t, seedDir)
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

			for _, row := range cases {
				t.Run(row.name, func(t *testing.T) {
					movingBorderReply(t, d.command("setblock "+row.removeCell+" minecraft:stone"), "commands.setblock.success")
					if row.remainingCell != "" {
						movingBorderReply(t, d.command("setblock "+row.remainingCell+" minecraft:stone"), "commands.setblock.success")
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, packet := range actor.InitialPackets() {
						clock.score(t, packet)
					}
					var tx int32
					read := func() (int32, float64, bool) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						checkJumpProbePose(t, "idle support", tag, row.pos)
						motion := playerJumpNBTMotion(t, tag)
						if motion[0] != 0 || motion[2] != 0 || tag["FallFlying"] != int8(0) ||
							tag["Health"] != float32(20) || tag["fall_distance"] != float64(0) {
							t.Fatalf("frame %d Motion=%.17g FallFlying=%v Health=%v fall distance=%v", frame, motion, tag["FallFlying"], tag["Health"], tag["fall_distance"])
						}
						return frame, motion[1], tag["OnGround"] == int8(1)
					}
					waitColdMotionFrame(t, ctx, actor, &clock, max(2, clock.frame+1))
					frame, vy, grounded := read()
					if !grounded || vy != supportedColdMotionY {
						t.Fatalf("frame %d did not settle before the edit: ground=%t MotionY=%.17g", frame, grounded, vy)
					}
					movingBorderReply(t, d.command("setblock "+row.removeCell+" minecraft:air"), "commands.setblock.success")
					movingBorderReply(t, d.command("execute if block "+row.removeCell+" minecraft:air"), "commands.execute.conditional.pass")
					if row.remainingCell != "" {
						movingBorderReply(t, d.command("execute if block "+row.remainingCell+" minecraft:stone"), "commands.execute.conditional.pass")
					}
					lastGround, end := frame, frame+8
					var firstAirborne int32
					const verticalDrag = float64(float32(0.98))
					for frame < end || (firstAirborne != 0 && frame < firstAirborne+3) {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						observed, got, onGround := read()
						if onGround {
							if firstAirborne != 0 || got != supportedColdMotionY {
								t.Fatalf("frame %d unexpected grounded MotionY=%.17g", observed, got)
							}
							lastGround = observed
						} else if row.remainingCell != "" {
							t.Fatalf("frame %d left the remaining support with MotionY=%.17g", observed, got)
						} else if firstAirborne == 0 {
							// The edit can land between samples. Match the first
							// airborne receipt to an elapsed gravity step.
							want := supportedColdMotionY
							for step := lastGround; step < observed && want != got; step++ {
								want = (want - 0.08) * verticalDrag
							}
							if want != got || got >= supportedColdMotionY {
								t.Fatalf("first airborne frame %d after grounded frame %d has invalid updates to MotionY=%.17g", observed, lastGround, got)
							}
							firstAirborne = observed
							t.Logf("support removed by frame %d, MotionY=%.17g", observed, got)
						} else {
							want := vy
							for step := frame; step < observed; step++ {
								want = (want - 0.08) * verticalDrag
							}
							if got != want {
								t.Fatalf("airborne frame %d MotionY=%.17g, want %.17g", observed, got, want)
							}
						}
						frame, vy = observed, got
					}
					if row.remainingCell == "" && firstAirborne == 0 {
						t.Fatalf("still grounded with MotionY=%.17g at frame %d after support removal", vy, frame)
					}
				})
			}
			if target.frozen {
				d.expectAge(age)
			}
		})
	}
}
