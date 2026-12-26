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

func TestNetherPortalDelayParity(t *testing.T) {
	const objective = "entryClock"
	// Use a new player for each arrival so no prior cooldown carries
	// into the next contact. Freeze after the running cases.
	cases := []struct {
		mode   string
		delay  int32
		rule   bool
		frozen bool
	}{
		{"creative", 0, true, false},
		{"survival", 0, true, false},
		{"survival", 1, true, false},
		{"adventure", 5, true, false},
		{"creative", 8, true, false},
		{"spectator", 0, true, false},
		{"survival", 10, false, false},
		{"survival", 9, true, true},
		{"creative", 0, true, true},
	}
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
							if !entering || sync >= 0 {
								return
							}
							got := decodeEndCreditsPose(t, p.Data)
							if got.flags != 0 || got.pos != [3]float64{4.5, -60, 2.5} {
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
						d.command("setblock 4 -60 2 minecraft:nether_portal", "commands.setblock.success")
					}
					d.command("execute if block 4 -60 2 minecraft:nether_portal", "commands.execute.conditional.pass")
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
					d.command(fmt.Sprintf("gamerule minecraft:allow_entering_nether_using_portals %t", tc.rule), "commands.gamerule.set")
					d.waitForPlayerClock(objective)
					d.command("execute if entity @s[gamemode="+tc.mode+"]", "commands.execute.conditional.pass_count")
					if frame < 0 {
						t.Fatal("no sidebar update")
					}
					entering = true
					if err := client.Command("tp @s 4.5 -60 2.5 0 0"); err != nil {
						t.Fatal(err)
					}
					last, err := client.WaitPacket(ctx, func(p conformance.Packet) bool {
						observe(p)
						return p.ID == server.IDPlayDisconnect || sync >= 0 && (frame > sync+tc.delay+12 || arrival >= 0 && frame >= arrival+3)
					})
					t.Logf("clock %d %+v frame=%d sync=%d arrival=%d delta=%d", index, tc, frame, sync, arrival, arrival-sync)
					if err != nil || last.ID == server.IDPlayDisconnect || sync < 0 {
						t.Fatal("missing transfer check", err)
					}
					want := sync + 1 + tc.delay
					if tc.mode == "spectator" || !tc.rule {
						want = -1
					}
					if arrival != want || arrival < 0 && frame <= sync+tc.delay+12 || arrival >= 0 && frame < arrival+3 {
						t.Fatalf("portal respawn at %d, want %d, last frame %d", arrival, want, frame)
					}
				})
			}
		})
	}
}
