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

type netherEntryCase struct {
	mode            string
	delay           int32
	enabled, frozen bool
	cellY           int
	scale           float64
	from            [3]float64
	move            bool
	to              [3]float64
	hit             bool
}

func TestNetherPortalDelayParity(t *testing.T) {
	// Use a fresh player per arrival, so no cooldown can carry over.
	var trials []netherEntryCase
	for _, tc := range []struct {
		mode         string
		delay        int32
		rule, frozen bool
	}{
		{"creative", 0, true, false}, {"survival", 0, true, false}, {"survival", 1, true, false}, {"adventure", 5, true, false}, {"creative", 8, true, false}, {"spectator", 0, true, false}, {"survival", 10, false, false}, {"survival", 9, true, true}, {"creative", 0, true, true},
	} {
		trials = append(trials, netherEntryCase{mode: tc.mode, delay: tc.delay, enabled: tc.rule, frozen: tc.frozen, cellY: -60, from: [3]float64{4.5, -60, 2.5}, hit: tc.rule && tc.mode != "spectator"})
	}
	runNetherEntry(t, trials)
}

func TestNetherPortalBodyParity(t *testing.T) {
	// Front and back edge controls straddle the inset by one millionth.
	// A single portal cell leaves the vertical extent independently testable.
	var cases []netherEntryCase
	for _, tc := range []struct {
		y                 int
		x, feet, z, scale float64
		hit               bool
	}{
		{-60, 4.5, -60, 2.5, 1, true},
		{-60, 3.700009, -60, 2.5, 1, false}, {-60, 3.700010, -60, 2.5, 1, true},
		{-60, 5.299990, -60, 2.5, 1, true}, {-60, 5.299991, -60, 2.5, 1, false},
		{-60, 4.5, -60, 1.700010, 1, true}, {-60, 4.5, -60, 3.299991, 1, false},
		{-60, 4.5, -59.000010, 2.5, 1, true}, {-60, 4.5, -59.000009, 2.5, 1, false},
		{-60, 4.5, -59, 2.5, 1, false},
		{-60, 3.4, -60, 2.5, 2, false}, {-60, 3.40001, -60, 2.5, 2, true},
		{-59, 4.5, -60, 2.5, 1, true}, {-59, 4.5, -60, 2.5, .5, false}, {-59, 4.5, -59.8, 2.5, .5, true},
		{-58, 4.5, -60, 2.5, 1, false}, {-58, 4.5, -60, 2.5, 2, true}, {-57, 4.5, -60, 2.5, 2, true},
	} {
		cases = append(cases, netherEntryCase{mode: "creative", enabled: true, cellY: tc.y, from: [3]float64{tc.x, tc.feet, tc.z}, scale: tc.scale, hit: tc.hit})
	}
	runNetherEntry(t, cases)
}

func TestNetherPortalPassengerParity(t *testing.T) {
	const name = "PortalRider"
	hosts := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
	})
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, name)
			defer c.Close()
			d := &combatClock{t: t, peer: c}
			d.command("tp @s 2.5 -60 8.5 0 0", "commands.teleport.success.location.single")
			d.freeze()
			const clock = "pTime"
			d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			d.waitForPlayerClock(clock)
			d.command("gamerule minecraft:players_nether_portal_creative_delay 0", "commands.gamerule.set")
			// The hull clears the block. Only the welded seat overlaps it.
			d.command("summon minecraft:oak_boat 4.5 -58.75 2.5 {NoGravity:1b,Tags:[PortalBoat]}", "commands.summon.success")
			d.command("setblock 4 -60 2 minecraft:nether_portal", "commands.setblock.success")
			d.command("execute if block 4 -60 2 minecraft:nether_portal", "commands.execute.conditional.pass")
			d.extra = []int32{server.IDPlayRespawn, server.IDPlaySyncPos, server.LatestVersion().IDs.PlaySetPassengers}
			var seat, paired bool
			d.observe = func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayRespawn:
					t.Fatal("transferred as passenger")
				case server.IDPlaySyncPos:
					got := decodeEndCreditsPose(t, p.Data)
					if seat || got.pos != [3]float64{4.5, -59.1625, 2.5} || got.flags != 24 {
						t.Fatalf("seat outside portal %+v", got)
					}
					seat = true
				case server.LatestVersion().IDs.PlaySetPassengers:
					r := protocol.NewPacketReader(p.Data)
					boat, a := r.VarInt()
					count, b := r.VarInt()
					id, cerr := r.VarInt()
					if !seat || paired || boat <= 0 || boat == c.EntityID || a != nil || b != nil || cerr != nil || count != 1 || id != c.EntityID || r.Remaining() != 0 {
						t.Fatalf("unexpected list %x", p.Data)
					}
					paired = true
				}
			}
			d.command("ride @s mount @e[tag=PortalBoat,limit=1]", "commands.ride.mount.success")
			d.waitPlayerFrames(clock, 14)
			d.command("execute if dimension minecraft:overworld if entity @s[x=4.5,y=-59.1625,z=2.5,distance=..0.00001]", "commands.execute.conditional.pass_count")
			d.command("execute on vehicle if entity @s[tag=PortalBoat]", "commands.execute.conditional.pass_count")
			if !seat || !paired {
				t.Fatalf("rider pose=%v passenger list=%v", seat, paired)
			}
		})
	}
}

func TestNetherPortalCrossingParity(t *testing.T) {
	var cases []netherEntryCase
	for _, tc := range []struct {
		from, to [3]float64
		hit      bool
	}{
		{[3]float64{3.5, -60, 2.5}, [3]float64{5.5, -60, 2.5}, true},
		{[3]float64{5.5, -60, 2.5}, [3]float64{3.5, -60, 2.5}, true},
		{[3]float64{4.5, -60, 1.5}, [3]float64{4.5, -60, 3.5}, true},
		{[3]float64{3.5, -60, 1.71}, [3]float64{5.5, -60, 1.71}, true},
		{[3]float64{3.5, -60, 1.7}, [3]float64{5.5, -60, 1.7}, false},
		{[3]float64{3.5, -60, 2.5}, [3]float64{3.5, -60, 2.5}, false},
		{[3]float64{3.5, -60, 1}, [3]float64{3.9, -60, 4}, false},
		{[3]float64{3, -60, 2}, [3]float64{4, -60, 5}, false},
		{[3]float64{3.9, -60, 4}, [3]float64{3.5, -60, 1}, true},
		{[3]float64{4, -60, 5}, [3]float64{3, -60, 2}, true},
		{[3]float64{3.5, -60, 1.5}, [3]float64{5.5, -60, 3.5}, false},
		{[3]float64{3.5, -58, 2.5}, [3]float64{4.5, -60, 4.5}, false},
		{[3]float64{3.5, -60, 2.5}, [3]float64{5.5, -60, 4.5}, true},
		{[3]float64{5.5, -60, 4.5}, [3]float64{3.5, -60, 2.5}, false},
		{[3]float64{4.5, -60, 1.5}, [3]float64{6.5, -60, 3.5}, false},
		{[3]float64{6.5, -60, 3.5}, [3]float64{4.5, -60, 1.5}, true},
		{[3]float64{3.5, -60, 2.5}, [3]float64{5.5, -60, 4.501}, false},
		{[3]float64{3.5, -60, 2.5}, [3]float64{5.501, -60, 4.5}, true},
		{[3]float64{4.5, -60, 1.5}, [3]float64{6.5, -60, 3.501}, true},
		{[3]float64{4.5, -60, 1.5}, [3]float64{6.501, -60, 3.5}, false},
		{[3]float64{3.5, -58, 2.5}, [3]float64{5.5, -60, 2.5}, true},
		{[3]float64{5.5, -60, 2.5}, [3]float64{3.5, -58, 2.5}, false},
		{[3]float64{4.5, -58, 1.5}, [3]float64{4.5, -60, 3.5}, true},
		{[3]float64{4.5, -60, 3.5}, [3]float64{4.5, -58, 1.5}, false},
		{[3]float64{3.5, -58, 2.5}, [3]float64{6.5, -60, 2.5}, true},
		{[3]float64{6.5, -60, 2.5}, [3]float64{3.5, -58, 2.5}, false},
	} {
		cases = append(cases, netherEntryCase{mode: "creative", enabled: true, cellY: -60, from: tc.from, move: true, to: tc.to, scale: 1, hit: tc.hit})
	}
	runNetherEntry(t, cases)
}

func runNetherEntry(t *testing.T, cases []netherEntryCase) {
	t.Helper()
	const objective = "entryClock"
	var names []string
	for i := range cases {
		names = append(names, fmt.Sprintf("EntryClock%d", i))
	}
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(names...)}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		for _, name := range names {
			s.SetOpLevel(name, 4)
		}
	})
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			for index, tc := range cases {
				t.Run(names[index], func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
					defer cancel()
					name := names[index]
					client := compactSaveOpen(t, ctx, host.addr, 776, name)
					frame, sync, arrival := int32(-1), int32(-1), int32(-1)
					entering := false
					observe := func(p conformance.Packet) {
						switch p.ID {
						case server.IDPlayUpdateScore:
							r := protocol.NewPacketReader(p.Data)
							player, a := r.String()
							obj, b := r.String()
							score, c := r.VarInt()
							if a != nil || b != nil || c != nil {
								t.Fatal("bad score")
							}
							if player == name && obj == objective {
								if frame >= 0 && score != frame+1 {
									t.Fatalf("jump %d .. %d", frame, score)
								}
								frame = score
							}
						case server.IDPlaySyncPos:
							if !entering || arrival >= 0 {
								return
							}
							if sync >= 0 {
								t.Fatalf("unexpected correction after entry: %+v", decodeEndCreditsPose(t, p.Data))
							}
							got := decodeEndCreditsPose(t, p.Data)
							if got.flags != 0 || got.pos != tc.from {
								t.Fatalf("bad sync %+v", got)
							}
							sync = frame
						case server.IDPlayRespawn:
							dim := decodeRespawnBlackbox(t, name, p.Data)
							if dim.dim != "minecraft:the_nether" || dim.dataKept != 3 || dim.cooldown != 10 || arrival >= 0 || sync < 0 {
								t.Fatalf("unexpected transfer %+v at %d", dim, frame)
							}
							arrival = frame
						}
					}
					d := &combatClock{t: t, peer: client, extra: []int32{server.IDPlayUpdateScore, server.IDPlaySyncPos, server.IDPlayRespawn}, observe: observe}
					if index == 0 {
						d.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
						d.command("scoreboard objectives setdisplay sidebar "+objective, "commands.scoreboard.objectives.display.set")
					}
					if tc.scale != 0 {
						d.command("tp @s 2.5 -60 8.5 0 0", "commands.teleport.success.location.single")
						d.command("attribute @s minecraft:gravity base set 0", "commands.attribute.base_value.set.success")
						if tc.scale != 1 {
							d.command(fmt.Sprintf("attribute @s minecraft:scale base set %g", tc.scale), "commands.attribute.base_value.set.success")
						}
					}
					if index == 0 || cases[index-1].cellY != tc.cellY {
						if index > 0 {
							d.command(fmt.Sprintf("setblock 4 %d 2 air", cases[index-1].cellY), "commands.setblock.success")
						}
						axis := "x"
						if tc.cellY > -60 {
							axis = "z"
						}
						d.command(fmt.Sprintf("setblock 4 %d 2 minecraft:nether_portal[axis=%s]", tc.cellY, axis), "commands.setblock.success")
					}
					d.command(fmt.Sprintf("execute if block 4 %d 2 minecraft:nether_portal", tc.cellY), "commands.execute.conditional.pass")
					if tc.mode != "creative" {
						d.command("gamemode "+tc.mode+" @s", "commands.gamemode.success.self")
					}
					if tc.frozen && (index == 0 || !cases[index-1].frozen) {
						d.freeze()
					}
					delay := "default"
					if tc.mode == "creative" || tc.mode == "spectator" {
						delay = "creative"
					}
					d.command(fmt.Sprintf("gamerule minecraft:players_nether_portal_%s_delay %d", delay, tc.delay), "commands.gamerule.set")
					d.command(fmt.Sprintf("gamerule minecraft:allow_entering_nether_using_portals %t", tc.enabled), "commands.gamerule.set")
					d.waitForPlayerClock(objective)
					// Attribute edits can precede the next refresh of collision dimensions.
					if tc.scale != 0 {
						goal := frame + 4
						p, err := client.WaitPacket(ctx, func(p conformance.Packet) bool { observe(p); return p.ID == server.IDPlayDisconnect || frame >= goal })
						if err != nil || p.ID == server.IDPlayDisconnect || frame < goal {
							t.Fatalf("scale change at %d waiting for %d: %v", frame, goal, err)
						}
					}
					d.command("execute if entity @s[gamemode="+tc.mode+"]", "commands.execute.conditional.pass_count")
					if frame < 0 {
						t.Fatal("no sidebar update")
					}
					entering = true
					if err := client.Command(fmt.Sprintf("tp @s %.9f %.9f %.9f 0 0", tc.from[0], tc.from[1], tc.from[2])); err != nil {
						t.Fatal(err)
					}
					if tc.move {
						// Leave the initial position for several frames before the one
						// movement packet. Both endpoints are clear of the portal.
						if _, err := client.WaitPacket(ctx, func(p conformance.Packet) bool {
							observe(p)
							return p.ID == server.IDPlayDisconnect || sync >= 0 && frame >= sync+4
						}); err != nil || arrival >= 0 || sync < 0 {
							t.Fatalf("bad starting position: %v sync %d arrival %d", err, sync, arrival)
						}
						sync = frame
						if err := client.Move(tc.to[0], tc.to[1], tc.to[2], 0, 0, true); err != nil {
							t.Fatal(err)
						}
					}
					last, err := client.WaitPacket(ctx, func(p conformance.Packet) bool {
						observe(p)
						return p.ID == server.IDPlayDisconnect || sync >= 0 && (frame > sync+tc.delay+12 || arrival >= 0 && frame >= arrival+3)
					})
					t.Logf("clock %d %+v frame=%d sync=%d arrival=%d delta=%d", index, tc, frame, sync, arrival, arrival-sync)
					if err != nil || last.ID == server.IDPlayDisconnect || sync < 0 {
						t.Fatal("missing transfer check", err)
					}
					if !tc.hit {
						if arrival >= 0 || frame <= sync+tc.delay+12 {
							t.Fatalf("unexpected transfer %d or incomplete observation through %d", arrival, frame)
						}
					} else if tc.move {
						// No synchronized receipt for the exact processing tick. The
						// counted delay from command teleports is checked separately.
						if arrival <= sync || arrival > sync+12 {
							t.Fatalf("crossing after %d arrived at %d", sync, arrival)
						}
					} else if want := sync + 1 + tc.delay; arrival != want {
						t.Fatalf("portal respawn at %d, want %d", arrival, want)
					}
					if !tc.hit {
						at := tc.from
						if tc.move {
							at = tc.to
						}
						d.command(fmt.Sprintf("execute if dimension minecraft:overworld if entity @s[x=%g,y=%g,z=%g,distance=..0.000001]", at[0], at[1], at[2]), "commands.execute.conditional.pass_count")
					}
					if arrival >= 0 && frame < arrival+3 {
						t.Fatalf("missing updates after %d, last frame %d", arrival, frame)
					}
				})
			}
		})
	}
}
