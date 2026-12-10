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

func TestPlayerGlideEnvironmentParity(t *testing.T) {
	const observer = "GlidePoolWatch"
	jar := blackboxJar(t)
	cases := []struct {
		name          string
		before, after string
		toggle        bool
		jumpOnly      bool
	}{
		{name: "GlideEnterWater", before: "air", after: "water"},
		{name: "GlideLeaveWater", before: "water", after: "air"},
		{name: "GlideLeaveLava", before: "lava", after: "air"},
		{name: "GlideLeaveLadder", before: "ladder", after: "air"},
		{name: "GlideTapLadder", before: "air", after: "ladder"},
		{name: "GlideToggleWater", before: "water", toggle: true},
		{name: "GlideToggleLava", before: "lava", toggle: true},
		{name: "GlideHitLadder", before: "air", after: "ladder-face"},
		{name: "GlideLadderJump", before: "ladder", jumpOnly: true},
	}
	seed := filepath.Join(t.TempDir(), "world")
	for i, row := range cases {
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{10.5, 170.5, 8.5 + float64(i)*4}},
			"FallFlying":     int8(1),
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"active_effects": nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"id": "minecraft:fire_resistance", "duration": int32(-1)},
			}},
			"equipment": map[string]any{"chest": map[string]any{"id": "minecraft:elytra", "count": int32(1)}},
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
				names := []string{observer}
				for _, row := range cases {
					names = append(names, row.name)
				}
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
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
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

			for i, row := range cases {
				if !target.frozen && row.after == "ladder" {
					continue
				}
				t.Run(row.name, func(t *testing.T) {
					pos := [3]float64{10.5, 170.5, 8.5 + float64(i)*4}
					z := int(pos[2])
					setContact := func(medium string) {
						t.Helper()
						block := "minecraft:" + medium
						switch medium {
						case "ladder", "ladder-face":
							supportX, supportZ, face := 11, z, "west"
							if medium == "ladder-face" {
								supportX, supportZ, face = 10, z+1, "north"
							}
							movingBorderReply(t, d.command(fmt.Sprintf("setblock %d 170 %d minecraft:stone", supportX, supportZ)), "commands.setblock.success")
							block = fmt.Sprintf("minecraft:ladder[facing=%s]", face)
							movingBorderReply(t, d.command(fmt.Sprintf("setblock 10 170 %d %s", z, block)), "commands.setblock.success")
						case "water", "lava":
							block += "[level=0]"
							fallthrough
						case "air":
							fill := fmt.Sprintf("fill 9 170 %d 11 172 %d %s", z-1, z+1, block)
							movingBorderReply(t, d.command(fill), "commands.fill.success")
						}
						movingBorderReply(t, d.command(fmt.Sprintf("execute if block 10 170 %d %s", z, block)), "commands.execute.conditional.pass")
					}
					if row.before != "air" {
						setContact(row.before)
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, packet := range actor.InitialPackets() {
						clock.score(t, packet)
					}
					var tx int32
					gliding := row.before != "ladder"
					sample := func() (int32, [3]float64, int16, bool) {
						t.Helper()
						tx++
						frame, tag := queryPlayerMotionTag(t, ctx, actor, &clock, tx)
						flag := tag["FallFlying"] == int8(1)
						checkPlayerGlideNBT(t, tag, pos, flag, 0, 0)
						air, ok := tag["Air"].(int16)
						if !ok || tag["Health"] != float32(20) || tag["fall_distance"] != float64(0) {
							t.Fatalf("frame %d Air=%v Health=%v fall distance=%v", frame, tag["Air"], tag["Health"], tag["fall_distance"])
						}
						return frame, playerJumpNBTMotion(t, tag), air, flag
					}
					var first, evaluated int32
					var origin [3]float64
					originAir := int16(300)
					for {
						frame, got, air, flag := sample()
						for ; evaluated < frame; evaluated++ {
							origin, originAir = glideEnvironmentStep(origin, originAir, row.before, gliding)
						}
						if wantFlag := gliding || frame == 0; !glideMotionNear(got, origin) || air != originAir || flag != wantFlag {
							t.Fatalf("frame %d in %s Motion=%.17g Air=%d glide=%t, want %.17g, %d and %t",
								frame, row.before, got, air, flag, origin, originAir, wantFlag)
						}
						if frame >= 8 {
							first = frame
							break
						}
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
					}
					if row.toggle {
						toggleGlide := func(previousFlag, wantFlag bool) {
							t.Helper()
							var action protocol.Buffer
							action.VarInt(actor.EntityID)
							action.VarInt(6)
							action.VarInt(0)
							if err := actor.SendPacket(server.IDPlayPlayerCommandSB, action.Bytes()); err != nil {
								t.Fatal(err)
							}
							until := evaluated + 6
							sawWanted := previousFlag == wantFlag
							for {
								frame, got, air, flag := sample()
								for ; evaluated < frame; evaluated++ {
									origin, originAir = glideEnvironmentStep(origin, originAir, row.before, flag)
								}
								if !glideMotionNear(got, origin) || air != originAir {
									t.Fatalf("frame %d after toggle in %s: Motion=%.17g Air=%d, want %.17g and %d",
										frame, row.before, got, air, origin, originAir)
								}
								if flag == wantFlag {
									sawWanted = true
								} else if sawWanted {
									t.Fatalf("frame %d after toggle in %s: glide=%t, want %t", frame, row.before, flag, wantFlag)
								}
								if frame >= until {
									break
								}
								waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							}
							if !sawWanted {
								t.Fatalf("toggle in %s never reached glide=%t", row.before, wantFlag)
							}
							t.Logf("toggle in %s retained Motion=%.17g with glide=%t through frame %d",
								row.before, origin, wantFlag, evaluated)
						}
						toggleGlide(true, false)
						toggleGlide(false, row.before == "lava")
						return
					}
					if row.jumpOnly {
						var input protocol.Buffer
						input.Byte(0x10)
						if err := actor.SendPacket(server.IDPlayPlayerInputSB, input.Bytes()); err != nil {
							t.Fatal(err)
						}
						for frame := first; frame < first+6; {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							observed, got, air, flag := sample()
							if !glideMotionNear(got, origin) || air != originAir || flag {
								t.Fatalf("frame %d with only jump input on the ladder: Motion=%.17g Air=%d glide=%t",
									observed, got, air, flag)
							}
							frame = observed
						}
						return
					}
					if !target.frozen && row.after != "ladder-face" {
						return
					}
					setContact(row.after)
					// Command arrival can fall on either side of a player
					// frame. Find the single contact-change frame that
					// accounts for every subsequent velocity and air sample.
					var switched int32
					for frame := first; frame < first+7; {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						observed, got, air, flag := sample()
						candidates := []int32{switched}
						if switched == 0 {
							candidates = candidates[:0]
							for c := first + 1; c <= observed+1; c++ {
								candidates = append(candidates, c)
							}
						}
						matched := false
						for _, change := range candidates {
							motion, remainingAir := origin, originAir
							for f := first + 1; f <= observed; f++ {
								medium := row.before
								if f >= change {
									medium = row.after
									if medium == "ladder-face" && f > change {
										medium = "ladder"
									}
								}
								motion, remainingAir = glideEnvironmentStep(motion, remainingAir, medium, gliding)
							}
							wantFlag := gliding && (observed < change || (row.after != "ladder" && row.after != "ladder-face"))
							if glideMotionNear(got, motion) && air == remainingAir && flag == wantFlag {
								matched = true
								if change <= observed {
									switched = change
								}
								break
							}
						}
						if !matched {
							t.Fatalf("frame %d after %s to %s: Motion=%.17g Air=%d glide=%t do not follow the contact transition",
								observed, row.before, row.after, got, air, flag)
						}
						frame = observed
					}
					if switched == 0 {
						t.Fatalf("no %s to %s motion transition after frame %d", row.before, row.after, first)
					}
					t.Logf("changed %s to %s on player frame %d", row.before, row.after, switched)
				})
			}
			if target.frozen {
				d.expectAge(age)
			}
		})
	}
}

func glideEnvironmentStep(motion [3]float64, air int16, medium string, gliding bool) ([3]float64, int16) {
	const waterDrag = float64(float32(0.8))
	y, z := motion[1], motion[2]
	if math.Abs(y) < 0.003 {
		y = 0
	}
	if math.Abs(z) < 0.003 {
		z = 0
	}
	switch medium {
	case "water":
		return [3]float64{0, y*waterDrag - 0.005, z * waterDrag}, air - 1
	case "lava":
		return [3]float64{0, y*0.5 - 0.02, z * 0.5}, min(300, air+4)
	case "ladder-face":
		return [3]float64{0, (float64(0.2) - 0.08) * float64(float32(0.98)), 0}, min(300, air+4)
	case "ladder":
		const limit = float64(float32(0.15))
		y = max(y, -limit)
		z = max(-limit, min(limit, z))
		return [3]float64{0, (y - 0.08) * float64(float32(0.98)), z * float64(float32(0.91))}, min(300, air+4)
	default:
		return neutralGlideHandoffStep(motion, gliding, false), min(300, air+4)
	}
}
