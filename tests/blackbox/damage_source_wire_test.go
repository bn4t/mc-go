//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Damage Event carries the victim and registry ID directly. The next two
// fields encode the cause first and the immediate source second, each
// offset by one. Zero means absent. Only an explicit location adds doubles.
func damageBodyBB(victim, kind, cause, direct int32, at *[3]float64) []byte {
	var b protocol.Buffer
	b.VarInt(victim)
	b.VarInt(kind)
	b.VarInt(cause + 1)
	b.VarInt(direct + 1)
	b.Bool(at != nil)
	if at != nil {
		for _, v := range at {
			b.Double(v)
		}
	}
	return b.Bytes()
}

func expectDamageCommandBB(t *testing.T, c *conformance.PlayClient, cmd string, want []byte, feedback string) {
	t.Helper()
	if feedback == "" {
		feedback = "commands.damage.success"
	}
	var hits int
	var replies []string
	for _, q := range capturePlayCommand(t, c, cmd, server.IDPlayDamageEvent) {
		if q.ID == server.IDPlayDamageEvent {
			hits++
			if want == nil || !bytes.Equal(q.Data, want) {
				t.Fatalf("%s damage %x, want %x", cmd, q.Data, want)
			}
		} else if k, _, ok := componentArgs(fmt.Sprintf("%x:%s", q.ID, q.Data)); ok && k != "commands.summon.success" {
			replies = append(replies, k)
		}
	}
	expected := 0
	if want != nil {
		expected = 1
	}
	if hits != expected || !slices.Equal(replies, []string{feedback}) {
		t.Fatalf("%s produced %d events, replies %q, want %d %s", cmd, hits, replies, expected, feedback)
	}
}

func TestDamageSourceWireParity(t *testing.T) {
	runMobAirProbe(t, "Painters", func(p *mobAirProbe) {
		c, t := p.client, p.t
		p.command("difficulty normal")
		p.command("gamemode creative")
		p.command("tp @s 8.5 -60 0.5 -90 0")
		if pos := entityVectorBB(t, p.query(c.EntityID, nil), "Pos"); pos != [3]float64{8.5, -60, .5} {
			t.Fatalf("unready %v", pos)
		}
		src := p.spawnAt("cow", 10.5, -60, `["caster"]`)
		direct := p.spawnAt("cow", 12.5, -60, `["bolt"]`)
		names := c.RegistryEntries("minecraft:damage_type")
		expected := strings.Fields("arrow bad_respawn_point cactus campfire cramming dragon_breath drown dry_out ender_pearl explosion fall falling_anvil falling_block falling_stalactite fireball fireworks fly_into_wall freeze generic generic_kill hot_floor in_fire in_wall indirect_magic lava lightning_bolt mace_smash magic mob_attack mob_attack_no_aggro mob_projectile on_fire out_of_world outside_border player_attack player_explosion sonic_boom spear spit stalagmite starve sting sulfur_cube_hot sweet_berry_bush thorns thrown trident unattributed_fireball wind_charge wither wither_skull")
		if len(names) != 51 || len(names) != len(expected) {
			t.Fatalf("damage_type registry %v", names)
		}
		for i, kind := range names {
			if kind != "minecraft:"+expected[i] {
				t.Fatalf("damage type %d: %q", i, kind)
			}
			id := p.spawnAt("cow", 6.5, -60, fmt.Sprintf(`["d_%d"]`, i))
			location := [3]float64{30.5, -60, -1.5}
			tc := []struct {
				suffix           string
				cause, immediate int32
				at               *[3]float64
			}{
				{"", -1, -1, nil},
				{" by @e[tag=caster,limit=1]", src, src, nil},
				{" by @e[tag=bolt,limit=1] from @e[tag=caster,limit=1]", src, direct, nil},
				{" at 30 -60 -2", -1, -1, &location},
			}[i%4]
			hit := fmt.Sprintf("damage @e[tag=d_%d,limit=1] 1 %s%s", i, kind, tc.suffix)
			expectDamageCommandBB(t, c, hit, damageBodyBB(id, int32(i), tc.cause, tc.immediate, tc.at), "")
		}

		// A command's position, anchor and rotation can all differ from the
		// player who submitted it. Check all bits of the source coordinates.
		for i, tc := range []struct {
			prefix, at string
			point      [3]float64
			failure    string
		}{
			{"", "at ^1 ^2 ^3", [3]float64{11.5, -58, -0.5}, ""},
			{"", "at ~2 ~-1 ~.5", [3]float64{10.5, -61, 1}, ""},
			{"execute positioned -12.75 4.5 66.125 run ", "at ~2 ~-1 ~.5", [3]float64{-10.75, 3.5, 66.625}, ""},
			{"execute as @e[tag=caster,limit=1] at @s rotated 0 0 run ", "at ^1 ^2 ^3", [3]float64{11.5, -58, 3.5000000000000004}, ""},
			{"execute positioned -12 4 66 rotated -90 0 run ", "at ^1 ^2 ^3", [3]float64{-8.5, 6, 65.5}, ""},
			{"execute anchored eyes run ", "at ^ ^ ^1", [3]float64{9.5, -58.37999999523163, 0.5}, ""},
			{"", "at ^1 ~2 ^3", [3]float64{}, "argument.pos.mixed"},
			{"", "at ~ ^ ~", [3]float64{}, "argument.pos.mixed"},
			{"", "at 2 5 ~9 foo", [3]float64{}, "command.unknown.argument"},
			{"execute positioned 0 0 0 rotated 33.5 -17.5 run ", "at ^1.75 ^-2.125 ^9.7", [3]float64{-3.4989909293029733, 0.8894603175032534, 9.713308338088924}, ""},
			{"execute positioned 121.5 30.75 88 rotated 97 31 run ", "at ^4 ^5 ^6", [3]float64{113.35189916070848, 31.945640621463525, 91.52963943643175}, ""},
			{"execute as @e[tag=caster,limit=1] at @s anchored eyes run ", "at ^ ^ ^1.25", [3]float64{10.5, -58.700000047683716, 1.75}, ""},
			{"execute positioned 1 2 3 rotated 0 0 anchored eyes run ", "at ^ ^ ^", [3]float64{1.5, 3.6200000047683716, 3.5}, ""},
			{"execute anchored eyes run ", "at ~ ~ ~", [3]float64{8.5, -60, 0.5}, ""},
			{"", "at ^ ^ ^", [3]float64{8.5, -60, 0.5}, ""},
			{"", "at ^ ^", [3]float64{}, "argument.pos3d.incomplete"},
			{"", "at 1 ~", [3]float64{}, "argument.pos3d.incomplete"},
			{"", "at ~e ~ ~", [3]float64{}, "parsing.double.expected"},
			{"", "at +1 0 8", [3]float64{}, "parsing.double.expected"},
			{"", "at 1.3.0 0 8", [3]float64{}, "parsing.double.invalid"},
			{"", "at 2 3^4 1", [3]float64{}, "argument.pos3d.incomplete"},
			{"", "at ~1 8 ^1", [3]float64{}, "argument.pos.mixed"},
			{"", "at 3 0 10.", [3]float64{3.5, 0, 10}, ""},
			{"", "at ^1 ^- ^0", [3]float64{}, "parsing.double.invalid"},
			{"", "at 1 3 5a", [3]float64{}, "command.expected.separator"},
			{"", "at ~ 3 4e12", [3]float64{}, "command.expected.separator"},
			{"", "at ~+1 2 3", [3]float64{}, "parsing.double.expected"},
			{"execute positioned -11.625 1.5 0 rotated -112.25 -24.5 run ", "at ^-9.375 ^-18.25 ^2.125", [3]float64{0.7184427698720057, -14.225650977556086, 5.579380392145637}, ""},
			{"execute positioned .25 2.5 0 rotated -96.25 -21.5 run ", "at ^-8.375 ^-16.25 ^3.125", [3]float64{9.970366094703872, -11.47478133287819, 7.861089955889879}, ""},
			{"execute positioned -11.625 3.5 0 rotated -80.25 -18.5 run ", "at ^-7.375 ^-14.25 ^4.125", [3]float64{-4.562508173602167, -8.705394807543247, 9.195877432187295}, ""},
			{"execute positioned .25 4.5 0 rotated -64.25 -15.5 run ", "at ^-6.375 ^-12.25 ^5.125", [3]float64{4.87714831305689, -5.935418535098032, 9.809149945624231}, ""},
			{"execute positioned -11.625 5.5 0 rotated -48.25 -12.5 run ", "at ^-5.375 ^-10.25 ^6.125", [3]float64{-9.087719368299487, -3.18177783409371, 9.968774322844105}, ""},
			{"execute positioned .25 6.5 0 rotated -32.25 -9.5 run ", "at ^-4.375 ^-8.25 ^7.125", [3]float64{1.0263044371223797, -0.4612317405702111, 9.92907018858238}, ""},
			{"execute positioned -11.625 7.5 0 rotated -16.25 -6.5 run ", "at ^-3.375 ^-6.25 ^8.125", [3]float64{-12.407529943770998, 2.2097089372906886, 9.873858406751749}, ""},
			{"execute positioned .25 8.5 0 rotated 0.25 -3.5 run ", "at ^-2.375 ^-4.25 ^9.125", [3]float64{-2.165391529942836, 4.814855436309191, 9.857047434130454}, ""},
			{"execute positioned -11.625 9.5 0 rotated 16.25 0.5 run ", "at ^-1.375 ^-2.25 ^10.125", [3]float64{-15.772474049011114, 7.1617529694198545, 9.816397532079497}, ""},
			{"execute positioned .25 10.5 0 rotated 32.25 3.5 run ", "at ^0.375 ^0.25 ^11.125", [3]float64{-5.365508782902827, 10.070533049958945, 10.10465752283878}, ""},
			{"execute positioned -11.625 11.5 0 rotated 48.25 6.5 run ", "at ^1.375 ^2.25 ^12.125", [3]float64{-19.886719656895092, 12.363263957952633, 9.717888012846384}, ""},
			{"execute positioned .25 12.5 0 rotated 64.25 9.5 run ", "at ^2.375 ^4.25 ^13.125", [3]float64{-11.009368508776094, 14.525949105991373, 8.568193183452388}, ""},
			{"execute positioned -11.625 13.5 0 rotated 80.25 12.5 run ", "at ^3.375 ^6.25 ^14.125", [3]float64{-25.9777524762915, 16.545317251909303, 6.39074561085762}, ""},
			{"execute positioned .25 14.5 0 rotated 96.25 15.5 run ", "at ^4.375 ^8.25 ^15.125", [3]float64{-16.906104075360492, 18.408868059324554, 3.023410374754171}, ""},
			{"execute positioned -11.625 15.5 0 rotated 112.25 18.5 run ", "at ^5.375 ^10.25 ^16.125", [3]float64{-30.823654765937256, 20.104929936735214, -1.5461879060788117}, ""},
			{"execute positioned .25 16.5 0 rotated 128.25 21.5 run ", "at ^6.375 ^12.25 ^17.125", [3]float64{-19.735318295935762, 21.622722253464836, -7.13717895100306}, ""},
		} {
			id := p.spawnAt("cow", 5.5, -60, fmt.Sprintf(`["m_%d"]`, i))
			hit := fmt.Sprintf("%sdamage @e[tag=m_%d,limit=1] 1 minecraft:generic %s", tc.prefix, i, tc.at)
			var want []byte
			if tc.failure == "" {
				want = damageBodyBB(id, 18, -1, -1, &tc.point)
			}
			expectDamageCommandBB(t, c, hit, want, tc.failure)
		}
	})
}

func TestDamageEventAudienceParity(t *testing.T) {
	const owner, watcher, remote = "Painters", "Gallery", "Lookout"
	hosts := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(owner, watcher, remote)}, func(s *server.Server) { s.ViewDistance = 3; s.SimulationDistance = 3 })
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			p := joinBoatViewer(t, ctx, host.addr, owner, 8.5)
			movingBorderReply(t, p.command("tick freeze"), "commands.tick.status.frozen")
			p.command("gamemode survival")
			p.command("difficulty normal")
			age := p.age()
			// Reserve IDs through a second VarInt byte. Keep these silent
			// controls well clear of the victims and of the remote player.
			for i := 0; i < 127; i++ {
				p.spawnAt("cow", -18.5, -40, `["unused"]`)
			}
			near := joinBoatViewer(t, ctx, host.addr, watcher, 12.5)
			far := joinBoatViewer(t, ctx, host.addr, remote, 44.5)
			near.command("gamemode survival")
			for i, pl := range []*entityReachProbe{p, near, far} {
				pos := entityVectorBB(t, pl.query(pl.client.EntityID, nil), "Pos")
				if pos != [3]float64{[]float64{8.5, 12.5, 44.5}[i], -60, .5} {
					t.Fatalf("viewer %d position %v", i, pos)
				}
			}
			src := p.spawnAt("cow", 13.5, -60, `["caster"]`)
			direct := p.spawnAt("cow", 14.5, -60, `["bolt"]`)
			target := p.spawnAt("cow", 8.5, -57, `["target"]`)
			if src < 128 || direct < 128 || target < 128 || near.client.EntityID < 128 {
				t.Fatal("single-byte ID fixture")
			}
			var adds [2][]int32
			var hits [2][][]byte
			observe := func(i int) func(conformance.Packet) {
				return func(q conformance.Packet) {
					switch q.ID {
					case server.IDPlaySpawnEntity:
						id, err := protocol.NewPacketReader(q.Data).VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == src || id == direct || id == target {
							adds[i] = append(adds[i], id)
						}
					case server.IDPlayDamageEvent:
						hits[i] = append(hits[i], slices.Clone(q.Data))
					}
				}
			}
			for i, v := range []*entityReachProbe{near, far} {
				v.query(v.client.EntityID, observe(i))
			}
			// Lookout tracks both attackers but not the cow or Painters. Gallery
			// is exactly 32 blocks from Lookout and sees its own incoming damage.
			if !slices.Equal(adds[0], []int32{src, direct, target}) || !slices.Equal(adds[1], []int32{src, direct}) {
				t.Fatalf("initial pairings %v", adds)
			}
			for j, tc := range []struct {
				cmd       string
				body      []byte
				remoteHit bool
			}{
				{"damage @e[tag=target,limit=1] 2 minecraft:arrow by @e[tag=bolt,limit=1] from @e[tag=caster,limit=1]", damageBodyBB(target, 0, src, direct, nil), false},
				{"damage @e[tag=target,limit=1] 1 minecraft:arrow by @e[tag=bolt,limit=1] from @e[tag=caster,limit=1]", nil, false},
				{"damage @s 1 minecraft:arrow by @e[tag=bolt,limit=1] from @e[tag=caster,limit=1]", damageBodyBB(p.client.EntityID, 0, src, direct, nil), false},
				{"execute as @e[tag=bolt,limit=1] run damage @s 2 minecraft:generic at ~ ~ ~", damageBodyBB(direct, 18, -1, -1, &[3]float64{8.5, -60, .5}), true},
				{"execute as @e[tag=caster,limit=1] run damage @s 1 minecraft:generic by @e[tag=bolt,limit=1] from @s", damageBodyBB(src, 18, src, direct, nil), true},
				{"damage Gallery 1 minecraft:generic at 1 -50 -3", damageBodyBB(near.client.EntityID, 18, -1, -1, &[3]float64{1.5, -50, -2.5}), true},
			} {
				var feedback string
				if tc.body == nil {
					feedback = "commands.damage.invulnerable"
				}
				expectDamageCommandBB(t, p.client, tc.cmd, tc.body, feedback)
				for i, v := range []*entityReachProbe{near, far} {
					v.query(v.client.EntityID, observe(i))
					var want [][]byte
					if tc.body != nil && (i == 0 || tc.remoteHit) {
						want = [][]byte{tc.body}
					}
					if !slices.EqualFunc(hits[i], want, bytes.Equal) {
						t.Fatalf("hit %d viewer %s got %x, want %x", j, v.client.Username(), hits[i], want)
					}
					hits[i] = nil
				}
			}
			p.expectAge(age)
		})
	}
}
