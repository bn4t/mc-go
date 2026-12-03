//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// TestPlayerNativeSaveMotionParity compares the file written by an explicit
// flush with owner Tag Queries while the actor stays connected.
func TestPlayerNativeSaveMotionParity(t *testing.T) {
	const observerName = "SaveMotionWatch"
	if os.Getenv(targetProp) != "" {
		t.Skip("native player-file comparison needs embedded mc-go configuration")
	}
	jar := blackboxJar(t)
	for _, endpoint := range []string{"vanilla", "mc-go"} {
		t.Run(endpoint, func(t *testing.T) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback unavailable")
			}
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			var addr string
			if endpoint == "vanilla" {
				addr, _ = startVanillaInDir(t, jar, port,
					map[string]string{"level-name": "world", "gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
					map[string]string{"ops.json": opsJSONFor(observerName, stationaryPlayer)}, dir)
			} else {
				addr = startMcGoCfg(t, port, func(s *server.Server) {
					s.WorldDir = worldDir
					s.GameMode = server.GameModeSurvival
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.OpsRequired = true
					s.SetOpLevel(observerName, 4)
					s.SetOpLevel(stationaryPlayer, 4)
				})
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, addr, 776, observerName)
			defer client.Close()
			watcher := airborneFrameObserver{t: t, ctx: ctx, client: client}
			watcher.command("fill -3 161 -6 4 161 2 minecraft:stone", "commands.fill.success")
			watcher.command("tp @s 0.5 162 -4.5 0 0", "commands.teleport.success.location.single")
			watcher.command("execute if block 0 161 0 minecraft:stone", "commands.execute.conditional.pass")
			watcher.command("tick freeze", "commands.tick.status.frozen")
			watcher.command("save-off", "commands.save.disabled")
			age := watcher.gameTime()
			watcher.command("scoreboard objectives add "+stationaryTime+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			watcher.command("scoreboard objectives setdisplay sidebar "+stationaryTime, "commands.scoreboard.objectives.display.set")

			actor := compactSaveOpen(t, ctx, addr, 776, stationaryPlayer)
			defer actor.Close()
			watcher.tracked.id = actor.EntityID
			owner := airborneFrameObserver{t: t, ctx: ctx, client: actor, tracked: stationaryPlayerFrames{id: actor.EntityID}}
			for _, p := range actor.InitialPackets() {
				if p.ID == server.IDPlayUpdateScore {
					owner.tracked.read(t, []string{fmt.Sprintf("%#x:%s", p.ID, p.Data)})
				}
			}
			initialFrame := owner.tracked.frame
			owner.waitFrame(initialFrame + 1)
			t.Logf("owner joined with play_time %d, received live frame %d", initialFrame, owner.tracked.frame)
			uuid := server.OfflineUUID(stationaryPlayer)
			savePath := filepath.Join(worldDir, "players", "data", server.DashUUID(uuid)+".dat")
			var previousFile [sha256.Size]byte
			standingBits := [3]uint64{0, 0xbfb41205c28f5c29, 0}
			capture := func(label string, before airborneFrameSample) {
				t.Helper()
				owner.command("save-all flush", "commands.save.success")
				ackFrame := owner.tracked.frame
				// Decode and archive the same compressed bytes captured before
				// another pose update, disconnect, or server shutdown.
				raw, err := os.ReadFile(savePath)
				if err != nil {
					t.Fatalf("%s read native actor save at flush completion: %v", label, err)
				}
				sum := sha256.Sum256(raw)
				if sum == previousFile {
					t.Fatalf("%s flush retained the prior checkpoint file", label)
				}
				previousFile = sum
				if err := os.WriteFile(filepath.Join(t.ArtifactDir(), label+".dat"), raw, 0o600); err != nil {
					t.Fatal(err)
				}
				value, err := readGzipNBTBlackbox(bytes.NewReader(raw))
				file, ok := value.(map[string]any)
				if err != nil || !ok {
					t.Fatalf("%s invalid native player file root %T: %v", label, value, err)
				}
				ground := int8(0)
				if before.ground {
					ground = 1
				}
				wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{before.pos[0], before.pos[1], before.pos[2]}}
				wantUUID := make([]int32, 4)
				for i := range wantUUID {
					wantUUID[i] = int32(binary.BigEndian.Uint32(uuid[4*i:]))
				}
				if !reflect.DeepEqual(file["UUID"], wantUUID) || file["Dimension"] != "minecraft:overworld" ||
					!reflect.DeepEqual(file["Pos"], wantPos) || file["OnGround"] != ground {
					t.Fatalf("%s unexpected checkpoint UUID=%v Dimension=%v Pos=%v OnGround=%v, want %v overworld %v ground %d",
						label, file["UUID"], file["Dimension"], file["Pos"], file["OnGround"], wantUUID, wantPos, ground)
				}
				motion := playerJumpNBTMotion(t, file)
				after := owner.pose(label+" after flush", before.pos, before.ground)
				if before.frame > ackFrame || ackFrame > after.frame {
					t.Fatalf("%s unordered owner/save frame receipts %d, %d, %d", label, before.frame, ackFrame, after.frame)
				}
				matchingFrames, continued := playerSaveMotionMatches(before, after, motion)
				fileBits, beforeBits, afterBits := playerSaveMotionBits(motion), playerSaveMotionBits(before.motion), playerSaveMotionBits(after.motion)
				t.Logf("%s save receipt at owner frame %d (samples %d -> %d) native file SHA-256 %x bytes=%d Pos=%v OnGround=%d Motion=%v bits=%016x matches preceding=%t following=%t candidate frames=%v observed recurrence=%t",
					label, ackFrame, before.frame, after.frame, sum, len(raw), file["Pos"], ground,
					motion, fileBits, beforeBits == fileBits, afterBits == fileBits, matchingFrames, continued)
				if !continued {
					t.Errorf("%s live Motion diverged from its recurrence at frames %d to %d: %016x -> %016x", label, before.frame, after.frame, beforeBits, afterBits)
				}
				if before.ground {
					if beforeBits != standingBits || afterBits != standingBits || fileBits != standingBits {
						t.Errorf("%s settled Motion before %016x, file %016x, after %016x, want %016x", label, beforeBits, fileBits, afterBits, standingBits)
					}
				} else if len(matchingFrames) == 0 {
					t.Errorf("%s saved Motion %016x matches no player frame between owner samples %d and %d", label, fileBits, before.frame, after.frame)
				}
			}
			standing := func(label string, pos [3]float64) airborneFrameSample {
				t.Helper()
				first := owner.pose(label+" ingress", pos, true)
				owner.waitFrame(first.frame + 4)
				a := owner.pose(label+" standing", pos, true)
				owner.waitFrame(a.frame + 2)
				b := owner.pose(label+" before flush", pos, true)
				if playerSaveMotionBits(a.motion) != playerSaveMotionBits(b.motion) {
					t.Fatalf("%s standing motion has not settled: %v -> %v", label, a.motion, b.motion)
				}
				return b
			}

			floor := [3]float64{.5, 162, .5}
			watcher.command("tp "+stationaryPlayer+" 0.5 162 0.5 0 0", "commands.teleport.success.location.single")
			owner.wait("supported position sync", func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySyncPos {
					return false
				}
				x, y, z, ok := parseSyncPos(p.Data)
				return ok && [3]float64{x, y, z} == floor
			})
			airborneFrameMove(t, actor, floor, true)
			capture("standing-control", standing("initial support", floor))

			takeoff := [3]float64{floor[0], floor[1] + .42, floor[2]}
			airborneFrameMove(t, actor, takeoff, false)
			flight := owner.pose("accepted takeoff before flush", takeoff, false)
			if flight.motion[0] != 0 || flight.motion[1] == 0 || flight.motion[2] != 0 {
				t.Fatalf("takeoff did not establish nonzero vertical owner motion: %v", flight.motion)
			}
			capture("airborne-takeoff", flight)

			airborneFrameMove(t, actor, floor, true)
			capture("supported-landing", standing("supported landing", floor))
			if got := watcher.gameTime(); got != age {
				t.Fatalf("world time changed over the frozen save checkpoints: %d -> %d", age, got)
			}
		})
	}
}

func playerSaveMotionBits(v [3]float64) [3]uint64 {
	return [3]uint64{math.Float64bits(v[0]), math.Float64bits(v[1]), math.Float64bits(v[2])}
}

// A flush may cross admitted player frames even with world time frozen.
// Enumerate the bracket's candidate file values and verify its final live value.
func playerSaveMotionMatches(before, after airborneFrameSample, saved [3]float64) ([]int32, bool) {
	var matching []int32
	want := before.motion
	for frame := before.frame; ; frame++ {
		if playerSaveMotionBits(want) == playerSaveMotionBits(saved) {
			matching = append(matching, frame)
		}
		if frame == after.frame {
			break
		}
		if !before.ground {
			want[1] = (want[1] - .08) * float64(float32(.98))
		}
	}
	return matching, playerSaveMotionBits(want) == playerSaveMotionBits(after.motion)
}
