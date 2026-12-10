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

func TestPlayerTrackedReboundParity(t *testing.T) {
	jar := blackboxJar(t)
	const loader, y, banked = "ReboundWatch", -57.5, 4.25
	const gravity, drag = .08, float64(float32(.98))
	rows := []struct {
		name, block string
		x, gap      float64
		blockX      int
		blockY      int
		sneak       bool
		bounce      float64
	}{
		{"ReboundAir", "", 10.5, 0, 10, 0, false, 0},
		{"ReboundSlime", "slime_block", 10.5, .5, 10, -59, false, 1},
		{"ReboundBed", "red_bed[part=foot,facing=south]", 10.5, .9375, 10, -59, false, .75},
		{"ReboundEdge", "slime_block", 10.75, .5, 11, -59, false, 1},
		{"ReboundSneak", "slime_block", 10.5, 1.5, 10, -60, true, 0},
		{"ReboundStone", "stone", 10.5, .5, 10, -59, false, 0},
	}
	seed := filepath.Join(t.TempDir(), "world")
	names := []string{loader}
	for i, row := range rows {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{row.x, y, 8.5 + float64(i)*3}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
			"fall_distance":  banked,
		})
	}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			cpWorld(t, seed, worldDir)
			var addr string
			if target == "mc-go" {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				defer stop()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			} else {
				address, stop := startVanillaInDir(t, jar, expiryPort(t), map[string]string{
					"view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
				}, map[string]string{"ops.json": opsJSONFor(names...)}, filepath.Dir(worldDir))
				defer stop()
				addr = address
			}
			ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
			defer cancel()
			watch := compactSaveOpen(t, ctx, addr, 776, loader)
			defer watch.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: watch}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			movingBorderReply(t, d.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective), "commands.scoreboard.objectives.display.set")
			movingBorderReply(t, d.command("scoreboard objectives add ReboundSneak minecraft.custom:minecraft.sneak_time"), "commands.scoreboard.objectives.add.success")
			for i, row := range rows {
				t.Run(row.name, func(t *testing.T) {
					z := 8.5 + float64(i)*3
					cell := fmt.Sprintf("%d %d %d minecraft:%s", row.blockX, row.blockY, int(z), row.block)
					if row.name == "ReboundBed" {
						head := fmt.Sprintf("10 %d %d minecraft:red_bed[part=head,facing=south]", row.blockY, int(z)+1)
						movingBorderReply(t, d.command("setblock "+head), "commands.setblock.success")
					}
					if row.block != "" {
						movingBorderReply(t, d.command("setblock "+cell), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+cell), "commands.execute.conditional.pass")
					}
					sensor := fmt.Sprintf("13 -58 %d", int(z))
					if row.block != "" {
						movingBorderReply(t, d.command("setblock "+sensor+" minecraft:sculk_sensor"), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+sensor+" minecraft:sculk_sensor[sculk_sensor_phase=inactive]"), "commands.execute.conditional.pass")
					}
					actor := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer actor.Close()
					if row.sneak {
						if err := actor.SendPacket(server.IDPlayPlayerInputSB, []byte{0x20}); err != nil {
							t.Fatal(err)
						}
					}
					clock := coldMotionClock{holder: row.name}
					for _, p := range actor.InitialPackets() {
						clock.score(t, p)
					}
					var tx int32
					var evaluated int32
					var wantY float64
					var onGround int8
					var sawCollision, sawRebound bool
					for clock.frame < 32 {
						tx++
						frame, tag := queryPlayerReboundTag(t, ctx, actor, &clock, tx)
						checkJumpProbePose(t, "rebound pose", tag, [3]float64{row.x, y, z})
						if tag["fall_distance"] != banked || tag["Health"] != float32(20) {
							t.Fatalf("frame %d fall distance %v health %v", frame, tag["fall_distance"], tag["Health"])
						}
						vy := playerJumpNBTMotion(t, tag)[1]
						for ; evaluated < frame; evaluated++ {
							onGround = 0
							if row.block != "" && wantY < -row.gap {
								onGround = 1
								fraction := -row.gap / wantY
								wantY = (fraction*gravity - wantY) * (1 + fraction*(drag-1)) * row.bounce
							}
							wantY = (wantY - gravity) * drag
						}
						if math.Float64bits(vy) != math.Float64bits(wantY) || tag["OnGround"] != onGround {
							t.Fatalf("frame %d got MotionY %.17g OnGround %v, want %.17g and %d", frame, vy, tag["OnGround"], wantY, onGround)
						}
						sawCollision = sawCollision || onGround == 1
						sawRebound = sawRebound || vy > 0
						waitColdMotionFrame(t, ctx, actor, &clock, frame+1)
					}
					if sawCollision != (row.block != "") || sawRebound != (row.bounce > 0) {
						t.Fatalf("collision observed=%v and upward velocity observed=%v", sawCollision, sawRebound)
					}
					t.Logf("checked %d player frames, collision=%v rebound=%v", evaluated, sawCollision, sawRebound)
					if row.sneak {
						p := &movingBorderDriver{t: t, ctx: ctx, client: actor}
						waitColdFireFrames(t, p, `execute if score @s ReboundSneak matches 1.. run tellraw @s "rebound-sneaked"`, "rebound-sneaked")
					}
					d.expectAge(age)
					if row.block != "" {
						d.step(age, 8)
						age += 8
						args := movingBorderReply(t, d.command("data get block "+sensor+" last_vibration_frequency"), "commands.data.block.query")
						if len(args) != 4 || (playerRotationTextBB(args[3]) == "2") != (row.bounce > 0) {
							t.Errorf("sculk receipt %v, want frequency 2 exactly when the player rebounds", args)
						}
						movingBorderReply(t, d.command("setblock "+sensor+" minecraft:air"), "commands.setblock.success")
					}
				})
			}
			d.expectAge(age)
		})
	}
}

func queryPlayerReboundTag(t *testing.T, ctx context.Context, actor *conformance.PlayClient, clock *coldMotionClock, tx int32) (int32, map[string]any) {
	t.Helper()
	var body protocol.Buffer
	body.VarInt(tx)
	body.VarInt(actor.EntityID)
	if err := actor.SendPacket(server.IDPlayEntityTagQuerySB, body.Bytes()); err != nil {
		t.Fatal(err)
	}
	p, err := actor.WaitPacket(ctx, func(p conformance.Packet) bool {
		clock.score(t, p)
		return p.ID == server.IDPlayTagQueryCB
	})
	if err != nil {
		t.Fatalf("waiting for player motion query %d: %v", tx, err)
	}
	r := bytes.NewReader(p.Data)
	got, idErr := protocol.ReadVarInt(r)
	value, nbtErr := nbt.ReadUnnamed(r)
	tag, ok := value.(map[string]any)
	if !ok || got != tx || idErr != nil || nbtErr != nil || r.Len() != 0 {
		t.Fatalf("invalid motion query got %d want %d tag %T errors %v %v", got, tx, value, idErr, nbtErr)
	}
	return clock.frame, tag
}
