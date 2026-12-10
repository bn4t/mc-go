//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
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

func TestPlayerCobwebMotionParity(t *testing.T) {
	testPlayerStuckMotionParity(t, "Web", "cobweb", float64(float32(.05)))
}

func TestPlayerBerryBushMotionParity(t *testing.T) {
	testPlayerStuckMotionParity(t, "Berry", "sweet_berry_bush[age=0]", .75)
}

func testPlayerStuckMotionParity(t *testing.T, prefix, block string, slowdown float64) {
	t.Helper()
	loader := prefix + "TravelWatch"
	const startX, y = 10.5, -57.5
	const gravity, drag = .08, float64(float32(.98))
	const resetY = -gravity * drag
	type lane struct {
		name    string
		z, endX float64
		blockX  int
		blockY  int
	}
	lanes := []lane{
		{prefix + "TravelAir", 8.5, 13.5, 0, 0},
		{prefix + "TravelFeet", 10.5, 13.5, 13, -58},
		{prefix + "TravelBelow", 12.5, 13.5, 13, -59},
		{prefix + "TravelCross", 14.5, 14.5, 12, -58},
	}
	jar := blackboxJar(t)
	names := []string{loader}
	seed := filepath.Join(t.TempDir(), "world")
	for _, row := range lanes {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{startX, y, row.z}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
		})
	}
	for _, endpoint := range []string{"vanilla", "mc-go"} {
		t.Run(endpoint, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			cpWorld(t, seed, worldDir)
			var addr string
			if endpoint == "vanilla" {
				address, stop := startVanillaInDir(t, jar, expiryPort(t),
					map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
					map[string]string{"ops.json": opsJSONFor(names...)}, filepath.Dir(worldDir))
				addr = address
				defer stop()
			} else {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				addr = address
				defer stop()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			loaderPeer := compactSaveOpen(t, ctx, addr, 776, loader)
			defer loaderPeer.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: loaderPeer}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")
			for _, row := range lanes {
				t.Run(row.name, func(t *testing.T) {
					if row.blockX != 0 {
						cell := fmt.Sprintf("%d %d %d minecraft:%s", row.blockX, row.blockY, int(row.z), block)
						movingBorderReply(t, d.command("setblock "+cell), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell), "commands.execute.conditional.pass")
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					clock := coldMotionClock{holder: row.name}
					for _, p := range actor.InitialPackets() {
						clock.score(t, p)
					}
					var transaction int32
					sample := func() (frame int32, pose [3]float64, vy float64) {
						transaction++
						return queryStuckTravelMotion(t, ctx, actor, &clock, transaction)
					}
					beforeFrame, beforePos, beforeY := sample()
					for beforeY > -.6 && beforeFrame < 20 {
						waitColdMotionFrame(t, ctx, actor, &clock, beforeFrame+1)
						beforeFrame, beforePos, beforeY = sample()
					}
					start := [3]float64{startX, y, row.z}
					if beforePos != start || beforeY > -.6 || beforeY < -2 {
						t.Fatalf("starting frame %d: pose %v, vertical motion %g", beforeFrame, beforePos, beforeY)
					}
					end := [3]float64{row.endX, y, row.z}
					if err := actor.Move(end[0], end[1], end[2], 0, 0, false); err != nil {
						t.Fatal(err)
					}
					frame, pose, velocity := sample()
					for pose != end && frame < beforeFrame+5 {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						frame, pose, velocity = sample()
					}
					if pose != end {
						t.Fatalf("movement not accepted by frame %d: pose %v, want %v", frame, pose, end)
					}
					anchor, want, stuck := beforeFrame, beforeY, false
					below := row.blockY == -59
					atFeet := row.blockY == -58 && row.blockX == int(row.endX)
					if row.blockX != 0 {
						for velocity != resetY && frame < beforeFrame+5 {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, pose, velocity = sample()
						}
						if velocity != resetY || pose != end {
							t.Fatalf("%s did not reset motion after frame %d: frame %d, pose %v, motion %g", block, beforeFrame, frame, pose, velocity)
						}
						anchor, want, stuck = frame, resetY, atFeet
					}
					if below {
						// The first reset can carry enough residual displacement
						// for one more contact. Start from the frame where gravity
						// has advanced the reset velocity without another contact.
						const afterReset = (resetY - gravity) * drag
						for velocity != afterReset && frame < beforeFrame+20 {
							waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
							frame, pose, velocity = sample()
						}
						if velocity != afterReset || pose != end {
							t.Fatalf("%s never left contact below the pose: frame %d, pose %v, motion %g", block, frame, pose, velocity)
						}
						anchor, want = frame, afterReset
					}
					frame, sampledThrough := anchor, anchor
					frames := int32(7)
					if below {
						frames = 12
					}
					for frame < anchor+frames {
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
						frame, pose, velocity = sample()
						for ; sampledThrough < frame; sampledThrough++ {
							beforeTravel := want
							displacement := beforeTravel
							if stuck {
								beforeTravel = 0
								displacement *= slowdown
							}
							stuck = atFeet || below && displacement < -.50001
							want = (beforeTravel - gravity) * drag
						}
						if pose != end || math.Float64bits(velocity) != math.Float64bits(want) {
							t.Fatalf("frame %d: pose %v, motion %g, want %v and %g", frame, pose, velocity, end, want)
						}
					}
					t.Logf("checked motion from frame %d through %d at %v", anchor, frame, end)
				})
			}
			d.expectAge(age)
		})
	}
}

func queryStuckTravelMotion(t *testing.T, ctx context.Context, client *conformance.PlayClient, clock *coldMotionClock, tx int32) (int32, [3]float64, float64) {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(client.EntityID)
	if err := client.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	p, err := client.WaitPacket(ctx, func(p conformance.Packet) bool {
		clock.score(t, p)
		return p.ID == server.IDPlayTagQueryCB
	})
	if err != nil {
		t.Fatalf("waiting for motion query %d: %v", tx, err)
	}
	r := bytes.NewReader(p.Data)
	id, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	tag, ok := value.(map[string]any)
	if a != nil || b != nil || !ok || id != tx || r.Len() != 0 {
		t.Fatalf("invalid motion query %d: got %d and %T, read errors %v %v", tx, id, value, a, b)
	}
	position, ok := tag["Pos"].(nbt.List)
	if !ok || position.Elem != nbt.TagDouble || len(position.Items) != 3 || tag["OnGround"] != int8(0) {
		t.Fatalf("invalid airborne pose: Pos=%#v OnGround=%v", tag["Pos"], tag["OnGround"])
	}
	pose := [3]float64{position.Items[0].(float64), position.Items[1].(float64), position.Items[2].(float64)}
	motion := playerJumpNBTMotion(t, tag)
	if motion[0] != 0 || motion[2] != 0 {
		t.Fatalf("unexpected lateral travel motion: %v", motion)
	}
	return clock.frame, pose, motion[1]
}
