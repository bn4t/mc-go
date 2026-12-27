//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestPortalRelativeScaleParity holds both frames fixed, so the search
// for a building site and the generated terrain cannot mask a change in
// the body's position relative to the portal.
func TestPortalRelativeScaleParity(t *testing.T) {
	const objective = "gateTurns"
	// Coordinates and rotations from unmodified 26.2 transfer packets.
	// Retain both off-plane entry offsets and all four axis pairs.
	cases := []struct {
		scale          float64
		sourceX, exitZ bool
		arrival        [3]float64
		turn           float32
	}{
		{1, true, true, [3]float64{4.5, 90.92307692836728, 4.055555558008422}, 90},
		{.5, true, true, [3]float64{4.5, 91.0081967232337, 4.026315790574417}, 90},
		{2, true, true, [3]float64{4.5, 90.61764708357286, 4.1250000062088175}, 90},
		{1.25, true, true, [3]float64{4.5, 90.86842105263158, 4.071428571428571}, 90},
		{1, true, false, [3]float64{4.055555558008422, 90.92307692836728, 4.5}, 0},
		{1, false, false, [3]float64{4.055555558008422, 90.92307692836728, 4.5}, 90},
		{1, false, true, [3]float64{4.5, 90.92307692836728, 4.055555558008422}, 0},
	}
	names := []string{"GateKeeper"}
	for i := range cases {
		names = append(names, fmt.Sprintf("GateBody%d", i))
	}
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "creative", "view-distance": "2", "simulation-distance": "2", "command-spam-threshold-seconds": "0",
	}, map[string]string{"ops.json": opsJSONFor(names...)}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		for _, name := range names {
			s.SetOpLevel(name, 4)
		}
	})
	defer tg.cleanup()
	run := func(tag, addr string) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		loader := compactSaveOpen(t, ctx, addr, 776, names[0])
		defer loader.Close()
		prepareAirTeleportNether(t, ctx, loader)
		d := &combatClock{t: t, peer: loader, receiptTimeout: 30 * time.Second}
		d.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.command("gamerule minecraft:players_nether_portal_creative_delay 0", "commands.gamerule.set")
		d.command("gamerule minecraft:allow_entering_nether_using_portals true", "commands.gamerule.set")
		// Install an empty chamber around the 4 by 5 exit. Both ends
		// and every surrounding frame block are in the opening column.
		d.command("fill 0 87 0 11 100 12 stone", "commands.fill.success")
		d.command("fill 0 87 0 11 100 12 air", "commands.fill.success")
		d.command("fill 4 89 2 4 95 7 obsidian", "commands.fill.success")
		d.command("fill 4 90 3 4 94 6 nether_portal[axis=z]", "commands.fill.success")
		for i, tc := range cases {
			scale := tc.scale
			// Finish the first four crossings with one unchanged pair,
			// then compare all remaining pairs of horizontal axes.
			sourceX, exitZ := tc.sourceX, tc.exitZ
			if i > 0 && cases[i-1].exitZ != exitZ {
				d.command("fill 0 87 0 11 100 12 air", "commands.fill.success")
				if exitZ {
					d.command("fill 4 89 2 4 95 7 obsidian", "commands.fill.success")
					d.command("fill 4 90 3 4 94 6 nether_portal[axis=z]", "commands.fill.success")
				} else {
					d.command("fill 2 89 4 7 95 4 obsidian", "commands.fill.success")
					d.command("fill 3 90 4 6 94 4 nether_portal[axis=x]", "commands.fill.success")
				}
			}
			pose := func() endCreditsPose {
				t.Helper()
				if exitZ {
					d.command("execute if block 4 90 3 nether_portal[axis=z]", "commands.execute.conditional.pass")
					d.command("execute if block 4 94 6 nether_portal[axis=z]", "commands.execute.conditional.pass")
				} else {
					d.command("execute if block 3 90 4 nether_portal[axis=x]", "commands.execute.conditional.pass")
					d.command("execute if block 6 94 4 nether_portal[axis=x]", "commands.execute.conditional.pass")
				}
				c := compactSaveOpen(t, ctx, addr, 776, names[i+1])
				defer c.Close()
				q := &combatClock{t: t, peer: c, receiptTimeout: 30 * time.Second}
				q.command("tp @s 10.5 -60 10.5 0 0", "commands.teleport.success.location.single")
				q.command("attribute @s minecraft:gravity base set 0", "commands.attribute.base_value.set.success")
				if i == 0 {
					q.command("fill 1 -60 2 8 -52 2 obsidian", "commands.fill.success")
					q.command("fill 2 -59 2 7 -53 2 nether_portal[axis=x]", "commands.fill.success")
				}
				from := [3]float64{3.5, -57.5, 2.625}
				if sourceX {
					q.command("execute if block 2 -59 2 nether_portal[axis=x]", "commands.execute.conditional.pass")
					q.command("execute if block 7 -53 2 nether_portal[axis=x]", "commands.execute.conditional.pass")
				} else {
					if cases[i-1].sourceX != sourceX {
						q.command("fill 1 -60 2 8 -52 2 air", "commands.fill.success")
						q.command("fill 2 -60 1 2 -52 8 obsidian", "commands.fill.success")
						q.command("fill 2 -59 2 2 -53 7 nether_portal[axis=z]", "commands.fill.success")
					}
					q.command("execute if block 2 -59 2 nether_portal[axis=z]", "commands.execute.conditional.pass")
					q.command("execute if block 2 -53 7 nether_portal[axis=z]", "commands.execute.conditional.pass")
					from = [3]float64{2.25, -57.5, 3.5}
				}
				if scale != 1 {
					q.command(fmt.Sprintf("attribute @s minecraft:scale base set %g", scale), "commands.attribute.base_value.set.success")
				}
				q.waitForPlayerClock(objective)
				goal := q.playerScore(objective) + 4
				deadline := time.Now().Add(20 * time.Second)
				for q.playerScore(objective) < goal {
					if time.Now().After(deadline) {
						t.Fatalf("%s scale %g no player frames", tag, scale)
					}
					time.Sleep(40 * time.Millisecond)
				}
				if err := c.Command(fmt.Sprintf("tp @s %g %g %g 25 10", from[0], from[1], from[2])); err != nil {
					t.Fatal(err)
				}
				var got endCreditsPose
				entered, changed, positioned := false, false, false
				f := newFastTravelTrace()
				ready, stop := context.WithTimeout(ctx, 40*time.Second)
				defer stop()
				_, err := c.WaitPacket(ready, func(p conformance.Packet) bool {
					switch p.ID {
					case server.IDPlayDisconnect:
						t.Fatalf("%s scale %g disconnected %x", tag, scale, p.Data)
					case server.IDPlayRespawn:
						fields := decodeRespawnBlackbox(t, "scaled exit", p.Data)
						if !entered || changed || fields.dim != "minecraft:the_nether" || fields.dataKept != 3 || fields.cooldown != 10 {
							t.Fatalf("%s scale %g invalid transfer %+v", tag, scale, fields)
						}
						changed = true
					case server.IDPlaySyncPos:
						pos := decodeEndCreditsPose(t, p.Data)
						if !changed {
							if entered || pos.pos != from || pos.flags != 0 || pos.yaw != 25 || pos.pitch != 10 {
								t.Fatalf("%s scale %g unexpected entry %+v", tag, scale, pos)
							}
							entered = true
						} else {
							if positioned {
								t.Fatalf("%s scale %g correction %+v", tag, scale, pos)
							}
							got = pos
							positioned = true
							if err := c.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
								t.Fatal(err)
							}
							f.loading = false
						}
					}
					f.observe(t, protocol.Packet{ID: p.ID, Data: p.Data})
					return positioned && f.arrived()
				})
				if err != nil {
					t.Fatalf("%s scale %g entered %v transferred %v arrived %v error %v", tag, scale, entered, changed, positioned, err)
				}
				t.Logf("%s %d sourceX %t exitZ %t scale %g arrival %+v", tag, i, sourceX, exitZ, scale, got)
				return got
			}()
			want := endCreditsPose{pos: tc.arrival, yaw: tc.turn, flags: 504}
			if pose != want {
				t.Errorf("%s case %d got %+v want %+v", tag, i, pose, want)
			}
		}
	}
	run("vanilla", tg.vanilla)
	run("mc-go", tg.mcgo)
}
