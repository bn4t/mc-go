//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestEntityTargetTeleportParity(t *testing.T) {
	const actorName, anchorName = "TpEntityActor", "TpEntityAnchor"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName, anchorName)}, nil)
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			anchor := compactSaveOpen(t, ctx, endpoint.addr, 776, anchorName)
			command := func(text, reply string) []any {
				t.Helper()
				return movingBorderReply(t, capturePlayCommand(t, actor, text), reply)
			}
			syncPose := func(client *conformance.PlayClient, command, reply string, want endCreditsPose) {
				t.Helper()
				packets := capturePlayCommand(t, client, command, server.IDPlaySyncPos)
				movingBorderReply(t, packets, reply)
				var poses []endCreditsPose
				for _, packet := range packets {
					if packet.ID == server.IDPlaySyncPos {
						poses = append(poses, decodeEndCreditsPose(t, packet.Data))
					}
				}
				t.Logf("%s => %+v", command, poses)
				if len(poses) != 1 || poses[0] != want {
					t.Errorf("%s position syncs %+v, want one %+v", command, poses, want)
				}
			}
			checkPose := func(selector string, want endCreditsPose) {
				t.Helper()
				args := command("data get entity "+selector+" Rotation", "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("%s rotation query arguments %+v", selector, args)
				}
				wantAngles := [2]float32{want.yaw, want.pitch}
				if got := playerRotationPairBB(playerRotationTextBB(args[1])); got != wantAngles {
					t.Errorf("%s live rotation %v, want %v", selector, got, wantAngles)
				}
				// Anchor the exact distance query without changing the
				// selector's own tag or name constraints.
				x, y, z := want.pos[0], want.pos[1], want.pos[2]
				positionSelector := strings.TrimSuffix(selector, "]") + ",distance=..0.000001]"
				command(fmt.Sprintf("execute positioned %g %g %g if entity %s", x, y, z, positionSelector),
					"commands.execute.conditional.pass_count")
			}

			command("tick freeze", "commands.tick.status.frozen")
			syncPose(actor, "tp @s 4.5 -58 4.5 33 15", "commands.teleport.success.location.single",
				endCreditsPose{pos: [3]float64{4.5, -58, 4.5}, yaw: 33, pitch: 15})
			entityDestination := endCreditsPose{pos: [3]float64{8.25, -55, 7.75}, yaw: -123.5, pitch: 27.25}
			command(`summon minecraft:armor_stand 8.25 -55 7.75 {Tags:["teleport_target"],Marker:1b,NoGravity:1b,Rotation:[-123.5f,27.25f]}`,
				"commands.summon.success")
			const target = "@e[tag=teleport_target,limit=1]"
			checkPose(target, entityDestination)
			syncPose(actor, "tp "+target, "commands.teleport.success.entity.single", entityDestination)
			checkPose("@a[name=TpEntityActor,limit=1]", entityDestination)

			playerDestination := endCreditsPose{pos: [3]float64{9.25, -56, 10.75}, yaw: 75.5, pitch: -31.25}
			syncPose(anchor, "tp @s 9.25 -56 10.75 75.5 -31.25", "commands.teleport.success.location.single", playerDestination)
			checkPose("@a[name=TpEntityAnchor,limit=1]", playerDestination)
			syncPose(actor, "execute rotated 95 -38 run tp @s "+anchorName, "commands.teleport.success.entity.single", playerDestination)
			checkPose("@a[name=TpEntityActor,limit=1]", playerDestination)

			command(`summon minecraft:armor_stand 4.5 -58 4.5 {Tags:["teleport_mover"],Marker:1b,NoGravity:1b,Rotation:[120.0f,-25.0f]}`,
				"commands.summon.success")
			const mover = "@e[tag=teleport_mover,limit=1]"
			checkPose(mover, endCreditsPose{pos: [3]float64{4.5, -58, 4.5}, yaw: 120, pitch: -25})
			command("tp "+mover+" "+target, "commands.teleport.success.entity.single")
			checkPose(mover, entityDestination)
		})
	}
}
