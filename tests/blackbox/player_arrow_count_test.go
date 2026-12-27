//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The target gets a private health update. Both clients receive
// the same changed entity fields, including the arrows that remain
// visible after a hit. Check the initial snapshot separately.
func TestPlayerArrowCountParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{
		"view-distance":                  "3",
		"command-spam-threshold-seconds": "0",
		"difficulty":                     "normal",
	}, map[string]string{"ops.json": opsJSONFor("PinOwner", "PinWatcher")}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "PinOwner")
			c := &combatClock{t: t, peer: peer, receiptTimeout: 20 * time.Second}
			c.freezeAt(3, 8.5, 136, 6.5, map[[2]int32]bool{{0, 0}: true})
			c.capture("gamemode creative @s")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_drops false", "commands.gamerule.set")
			c.command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
			c.command("time set 18000", "commands.time.set.absolute")
			c.command("difficulty hard", "commands.difficulty.success")
			c.command("fill 0 135 0 15 135 15 stone", "commands.fill.success")
			c.capture("kill @e[type=!player]")
			c.waitForEntityTicks([2]int32{0, 0})
			c.command("tick rate 40", "commands.tick.rate.success")
			c.extra = append(c.extra, server.IDPlayDamageEvent, server.IDPlaySetHealth)
			c.command("scoreboard objectives add PClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			c.waitForPlayerClock("PClock")
			c.command("gamemode survival @s", "commands.gamemode.success.self")
			c.advance(20)
			c.waitPlayerFrames("PClock", 3)
			var victim, viewer []string
			var shot int32
			observe := func(list *[]string) func(conformance.Packet) {
				return func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlayDamageEvent, server.IDPlayEntityMetadata:
						id, err := r.VarInt()
						if err != nil {
							t.Fatal("entity id", err)
						}
						if id != peer.EntityID {
							return
						}
						if p.ID == server.IDPlayDamageEvent {
							typ, a := r.VarInt()
							cause, b := r.VarInt()
							direct, d := r.VarInt()
							pos, e := r.Bool()
							if a != nil || b != nil || d != nil || e != nil || typ != 0 || shot <= 0 || cause != shot+1 || direct != shot+1 || pos || r.Remaining() != 0 {
								t.Fatal("damage", shot, p.Data)
							}
							*list = append(*list, "hit")
						} else {
							b, _ := r.Read(r.Remaining())
							*list = append(*list, fmt.Sprintf("%x", b))
						}
					case server.IDPlaySpawnEntity:
						sp, ok := dfDecodeSpawn(p.Data)
						if !ok {
							t.Fatal("spawn", p.Data)
						}
						if sp.eid == peer.EntityID {
							*list = append(*list, "paired")
						}
						if list == &victim && sp.typ == mustEType(t, "arrow") {
							if sp.data != 0 || shot != 0 {
								t.Fatal("unexpected arrow", sp, shot)
							}
							shot = sp.eid
						}
					case server.IDPlaySetHealth:
						h, err := r.Float()
						if err != nil {
							t.Fatal("health", err)
						}
						*list = append(*list, fmt.Sprintf("hp(%g)", h))
					}
				}
			}
			c.observe = observe(&victim)
			var late *combatClock
			check := func(stage string, got, want []string) {
				t.Helper()
				if !slices.Equal(got, want) {
					t.Fatalf("%s got %v want %v", stage, got, want)
				}
			}
			for i, tc := range []struct{ tag, hp, meta string }{
				{"", "hp(18)", "0903419000000c0101ff"},
				{",PierceLevel:1b", "hp(16)", "090341800000ff"},
				{"", "hp(14)", "0903416000000c0102ff"},
				{",damage:0d", "", ""},
				{"", "hp(12)", "0903414000000c0103ff"},
			} {
				c.command("tp @s 8.5 136 6.5 0 0", "commands.teleport.success.location.single")
				if err := peer.Move(8.5, 136, 6.5, 0, 0, true); err != nil {
					t.Fatal(err)
				}
				c.advance(15)
				c.waitPlayerFrames("PClock", 2)
				if late != nil {
					late.now()
				}
				check("before next hit", victim, nil)
				check("observer before next hit", viewer, nil)
				shot = 0
				c.command("summon arrow 8.5 136.4 5.75 {Motion:[0d,0d,1d]"+tc.tag+"}", "commands.summon.success")
				c.advance(1)
				c.waitPlayerFrames("PClock", 3)
				if late != nil {
					late.now()
				}
				if shot <= 0 {
					t.Fatal(i, "missing arrow")
				}
				if tc.meta == "" {
					check("zero damage", victim, nil)
					check("observed zero damage", viewer, nil)
				} else {
					check("target", victim, []string{"hit", tc.hp, tc.meta})
					if late != nil {
						check("observer", viewer, []string{"hit", tc.meta})
					}
				}
				victim = nil
				viewer = nil
				if i == 0 {
					// A new tracker sees current fields, including the existing
					// arrow, without making the target repeat that update.
					c.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
					c.command("setworldspawn 10 136 10", "commands.setworldspawn.success")
					c.command("tp @s 264.5 136 6.5 0 0", "commands.teleport.success.location.single")
					if err := peer.Move(264.5, 136, 6.5, 0, 0, true); err != nil {
						t.Fatal(err)
					}
					watcher := openChatTestPeer(t, host.addr, "PinWatcher")
					late = &combatClock{t: t, peer: watcher, receiptTimeout: 20 * time.Second}
					late.freezeAt(3, 11.5, 136, 10.5, map[[2]int32]bool{{0, 0}: true})
					late.extra = []int32{server.IDPlayDamageEvent}
					late.observe = observe(&viewer)
					c.command("tp @s 8.5 136 6.5 0 0", "commands.teleport.success.location.single")
					if err := peer.Move(8.5, 136, 6.5, 0, 0, true); err != nil {
						t.Fatal(err)
					}
					for n := 0; n < 20 && len(viewer) < 2; n++ {
						c.advance(2)
						late.now()
					}
					check("new tracker", viewer, []string{"paired", "0903419000000c010110007fff"})
					viewer = nil
				}
				c.capture("kill @e[type=arrow]")
			}
			c.command("tick rate 100", "commands.tick.rate.success")
			// A player receives living ticks while the rest of the world is frozen.
			c.waitPlayerFrames("PClock", 610)
			late.now()
			check("frozen player", victim, []string{"0c0102ff"})
			check("frozen observer", viewer, []string{"0c0102ff"})
		})
	}
}
