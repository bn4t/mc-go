//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestCommandDimensionCooldownParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	const witnessName = "CooldownWatch"
	props := map[string]string{
		"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
	}
	ops := map[string]string{"ops.json": opsJSONFor(coldPortalPlayer, witnessName)}
	source, _ := seedColdPortalWorld(t, ctx, jar, props, ops)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback unavailable")
			}
			dir := t.TempDir()
			world := filepath.Join(dir, "world")
			copyColdPortalWorld(t, source, world)
			var address string
			if target == "vanilla" {
				addr, stop := startVanillaInDir(t, jar, port, props, ops, dir)
				defer stop()
				address = addr
			} else {
				address = startMcGoCfg(t, port, func(s *server.Server) {
					s.WorldDir = world
					s.GameMode = server.GameModeAdventure
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.GenerateStructures = false
				})
			}
			actor := compactSaveOpen(t, ctx, address, 776, coldPortalPlayer)
			defer actor.Close()
			checkColdPortalJoinField(t, actor, coldPortalSeed)
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			witness := compactSaveOpen(t, ctx, address, 776, witnessName)
			defer witness.Close()
			checkColdPortalJoinField(t, witness, 0)
			w := movingBorderDriver{t: t, ctx: ctx, client: witness}
			checkCommandDimensionCooldown(t, ctx, actor, &w, coldPortalPlayer, 12.5, true)
			checkCommandDimensionCooldown(t, ctx, witness, &d, witnessName, 14.5, false)
			d.expectAge(age)
		})
	}
}

func checkCommandDimensionCooldown(t *testing.T, ctx context.Context, actor *conformance.PlayClient, witness *movingBorderDriver, name string, x float64, positive bool) {
	t.Helper()
	const nether = "minecraft:the_nether"
	if err := actor.Command(fmt.Sprintf("execute in %s run tp @s %g 144 3.5 17.25 -5.5", nether, x)); err != nil {
		t.Fatal(err)
	}
	var live int32
	arrival := readEndCooldownArrival(t, actor, name, nether, func() {
		// The observer samples while the transfer is still unconfirmed. The
		// actor sends the current acknowledgement when it reads Sync Position.
		live = readEndReturnInteger(t, witness, "data get entity "+name+" PortalCooldown", "commands.data.entity.query")
		if positive && (live <= 0 || live > coldPortalSeed) || !positive && live != 0 {
			t.Fatalf("%s live cooldown %d before position confirmation, positive=%t", name, live, positive)
		}
	})
	wantPose := endCreditsPose{pos: [3]float64{x, 144, 3.5}, yaw: 17.25, pitch: -5.5}
	t.Logf("%s command transfer Respawn cooldown=%d live=%d pose=%+v", name, arrival.info.cooldown, live, arrival.pose)
	checkEndCooldownArrival(t, name, arrival, 3, live, 3, wantPose)
	arrival.awaitTerrain(t, ctx, actor, name)
	d := movingBorderDriver{t: t, ctx: ctx, client: actor}
	requireAnchorHandoffState(&d, "command-cooldown-arrival-"+name,
		fmt.Sprintf("if dimension %s if entity @s[x=%g,y=144,z=3.5,distance=..0.01]", nether, x))
}
